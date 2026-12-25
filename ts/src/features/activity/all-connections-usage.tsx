import {
  useContext,
  useEffect,
  useMemo,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from "react";
import {
  CompactNumber,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  TableSection,
} from "@lesomnus/nox";
import type {
  ConversationStatsReply,
  ConversationStatsRequestSchema,
  ConversationStatsValues,
} from "#gen/cxz/session_svc_pb";
import type { MessageInitShape } from "@bufbuild/protobuf";
import { key } from "@lesomnus/payday/store";
import { useRouteConnections } from "#src/app/router.tsx";
import {
  ConnectionScope,
  WorkspaceConnectionAccess,
  WorkspaceInventories,
} from "#src/app/workspace-connections.ts";
import {
  accountRef,
  listAccounts,
} from "#src/features/accounts/account-data.ts";
import type { Connection } from "#src/shared/api/connection.ts";
import {
  ACCOUNT_INFO_TTL,
  ACCOUNT_LIST_KEY,
  USAGE_TTL,
} from "#src/shared/api/read-cache.ts";
import { ResourceLayout } from "#src/shared/components/resource-layout.tsx";
import resourceTableStyles from "#src/shared/components/resource-table.module.css";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import { UsagePanel, type UsagePanelRead } from "./usage-panel";
import { usageActivityRange } from "./usage-activity-data";
import {
  mergeAccountUsage,
  sumUsage,
  usageInstallations,
  type AccountUsage,
  type AccountUsageRow,
} from "./usage-aggregate";
import {
  usageProblemMessage,
  UsageReads,
  type UsageRead,
  type UsageSource,
} from "./usage-reads";
import styles from "./all-connections-usage.module.css";

const TIMEOUT_MS = 20_000;
// An account list and then the usage of each account.
const ACCOUNTS_TIMEOUT_MS = 35_000;
const PERIOD_MS = 30n * 86_400_000n;
const cachePrefix = "usage/all/";

async function readUsage(
  c: Connection,
  request: MessageInitShape<typeof ConversationStatsRequestSchema>,
  signal: AbortSignal,
) {
  const reply = await c.sessions.conversationStats(request, {
    signal,
    timeoutMs: TIMEOUT_MS,
  });
  // An answer without a total says nothing, which is not zero.
  if (!reply.total) throw new Error(t("The answer has no usage in it."));
  return reply;
}

async function readAccounts(
  c: Connection,
  range: { fromMs: bigint; toMs: bigint },
  signal: AbortSignal,
): Promise<AccountUsage[]> {
  const accounts = await c.reads.read(
    ACCOUNT_LIST_KEY,
    ACCOUNT_INFO_TTL,
    (signal) => listAccounts(c, signal),
    signal,
  );
  return Promise.all(
    accounts.map(async (account): Promise<AccountUsage> => {
      try {
        const identity = account.id.length ? key(account.id) : account.alias;
        const reply = await c.reads.read(
          `${cachePrefix}account/${identity}`,
          USAGE_TTL,
          (signal) =>
            readUsage(
              c,
              {
                ...range,
                account: account.id.length
                  ? { key: { case: "id", value: account.id } }
                  : accountRef(account.alias),
              },
              signal,
            ),
          signal,
        );
        return { account, values: reply.total };
      } catch (problem) {
        return { account, problem };
      }
    }),
  );
}

/** Asks each source once for each version; nothing while there is none. */
function useUsageReads<T>(
  sources: readonly UsageSource<Connection>[],
  version: string | undefined,
  timeoutMs: number,
  read: (c: Connection, signal: AbortSignal) => Promise<T>,
) {
  const [reads] = useState(() => new UsageReads<Connection, T>(timeoutMs));
  useEffect(() => {
    if (version !== undefined) reads.sync(sources, version, read);
    // `read` only says how; what is asked is the version.
  }, [reads, sources, version]);
  useEffect(() => () => reads.dispose(), [reads]);
  return useSyncExternalStore(reads.subscribe, reads.snapshot);
}

function useCombined(
  reads: ReadonlyMap<string, UsageRead<ConversationStatsReply>>,
): UsagePanelRead {
  return useMemo(() => {
    const rows = [...reads.values()];
    return {
      data: sumUsage(rows.flatMap(({ data }) => (data ? [data] : []))),
      loading: rows.some(({ loading }) => loading),
      fromCache: false,
    };
  }, [reads]);
}

/**
 * Usage over every connection this browser can open. No server adds it up: a
 * hub's gateway keeps nothing, so each connection is asked here.
 */
export function AllConnectionsUsage({ c }: { c: Connection }) {
  useLocale();
  const entries = useRouteConnections();
  const inventories = useContext(WorkspaceInventories);
  const scope = useContext(ConnectionScope);
  const access = useContext(WorkspaceConnectionAccess);
  const unavailable = access?.unavailable;
  const sources = useMemo(
    () =>
      usageInstallations(
        entries,
        new Map(
          inventories?.map(({ handle, connection }) => [
            handle,
            connection,
          ]) ?? [[scope, c]],
        ),
        unavailable ?? new Map(),
      ),
    [entries, inventories, scope, c, unavailable],
  );
  // One end for every connection, so that a day is the same day in each.
  const [round, setRound] = useState(() => ({
    version: 0,
    toMs: BigInt(Date.now()),
  }));
  const [weeks, setWeeks] = useState<number>();
  const recentRange = { fromMs: round.toMs - PERIOD_MS, toMs: round.toMs };
  const recent = useUsageReads(
    sources,
    String(round.version),
    TIMEOUT_MS,
    (c, signal) =>
      c.reads.read(
        `${cachePrefix}recent`,
        USAGE_TTL,
        (signal) => readUsage(c, recentRange, signal),
        signal,
      ),
  );
  // What did not answer the first question is not asked the others.
  const answered = useMemo(
    () => sources.filter(({ id }) => recent.get(id)?.data),
    [sources, recent],
  );
  const history = useUsageReads(
    answered,
    weeks ? `${round.version}/${weeks}` : undefined,
    TIMEOUT_MS,
    (c, signal) => {
      const range = usageActivityRange(weeks!, round.toMs);
      return c.reads.read(
        `${cachePrefix}history/${range.fromMs}`,
        USAGE_TTL,
        (signal) => readUsage(c, range, signal),
        signal,
      );
    },
  );
  const accounts = useUsageReads(
    answered,
    String(round.version),
    ACCOUNTS_TIMEOUT_MS,
    (c, signal) => readAccounts(c, recentRange, signal),
  );
  const recentTotal = useCombined(recent);
  const days = useCombined(history);
  const rows = sources.map((source) => ({
    ...source,
    name: source.aliases.join(", "),
    recent: recent.get(source.id) ?? { loading: true },
    history: history.get(source.id),
    accounts: accounts.get(source.id),
  }));
  const problems = rows.filter(({ recent }) => recent.problem !== undefined);
  const waiting = rows.filter(
    ({ recent }) => !recent.data && recent.problem === undefined,
  );
  const undated = rows.filter(({ history }) => history?.problem !== undefined);
  const accountRows = useMemo(
    () =>
      mergeAccountUsage(
        sources.map(({ id, aliases }) => ({
          connection: aliases.join(", "),
          accounts: accounts.get(id)?.data ?? [],
        })),
      ),
    [sources, accounts],
  );

  function refresh() {
    for (const { client, handles } of sources) {
      client?.reads.invalidatePrefix(cachePrefix);
      client?.reads.invalidate(ACCOUNT_LIST_KEY);
      if (!client) for (const handle of handles) void access?.retry(handle);
    }
    setRound(({ version }) => ({
      version: version + 1,
      toMs: BigInt(Date.now()),
    }));
  }

  return (
    <ResourceLayout>
      <UsagePanel
        title={t("Usage of all connections")}
        stats={recentTotal}
        history={days}
        weeks={weeks}
        onWeeksChange={setWeeks}
        refresh={refresh}
        refreshVersion={round.version}
      >
        <div className={styles.notice} role="status">
          {problems.length > 0 && (
            <p data-partial>
              {t(
                "Partial total: {count} of {total} connections. Not counted: {names}.",
                {
                  count: answered.length,
                  total: rows.length,
                  names: names(problems),
                },
              )}
            </p>
          )}
          {waiting.length > 0 && (
            <p>{t("Still waiting for: {names}.", { names: names(waiting) })}</p>
          )}
          {undated.map(({ id, name, history }) => (
            <p key={id}>
              {t("Daily activity is without {name}: {reason}", {
                name,
                reason: usageProblemMessage(history?.problem),
              })}
            </p>
          ))}
        </div>
      </UsagePanel>
      <UsageTable label={t("Usage by connection")} heading={t("Connection")}>
        {rows.map(({ id, name, aliases, recent }) => (
          <TableRow
            key={id}
            data-usage-connection={aliases[0]}
            aria-busy={recent.loading}
          >
            <TableHead scope="row">
              <Identity
                title={name}
                detail={
                  aliases.length > 1
                    ? t("The same installation, counted once")
                    : undefined
                }
              />
            </TableHead>
            <UsageCells
              values={recent.data?.total}
              reason={
                recent.problem === undefined
                  ? undefined
                  : usageProblemMessage(recent.problem)
              }
            />
          </TableRow>
        ))}
      </UsageTable>
      <UsageTable
        label={t("Usage by account")}
        heading={t("Account")}
        note={
          <>
            {t(
              "An account is one row over several connections only where they agree on its profile key. Otherwise it is listed for each connection.",
            )}
            {rows.map(
              ({ id, name, accounts }) =>
                accounts?.problem !== undefined && (
                  <span key={id} role="alert">
                    {t("Accounts of {name} are unavailable: {reason}", {
                      name,
                      reason: usageProblemMessage(accounts.problem),
                    })}
                  </span>
                ),
            )}
            {rows.some(({ accounts }) => accounts?.loading) && (
              <span>{t("Loading…")}</span>
            )}
          </>
        }
      >
        {accountRows.map((row) => (
          <TableRow
            key={JSON.stringify([
              row.connections,
              row.account.id.length ? key(row.account.id) : row.account.alias,
            ])}
          >
            <TableHead scope="row">
              <Identity
                title={row.account.name || row.account.alias}
                detail={accountDetail(row)}
              />
            </TableHead>
            <UsageCells
              values={row.values}
              reason={row.missing
                .map(({ problem }) => usageProblemMessage(problem))
                .join(" ")}
            />
          </TableRow>
        ))}
      </UsageTable>
    </ResourceLayout>
  );
}

const names = (rows: readonly { name: string }[]) =>
  rows.map(({ name }) => name).join(", ");

function accountDetail({
  account,
  connections,
  missing,
  values,
}: AccountUsageRow) {
  const where = [account.agent, connections.join(" + ")].join(" · ");
  return values && missing.length
    ? `${where} · ${t("Partial, without {names}", {
        names: missing.map(({ connection }) => connection).join(", "),
      })}`
    : where;
}

function Identity({ title, detail }: { title: string; detail?: string }) {
  return (
    <span className={resourceTableStyles.identity}>
      <span className={resourceTableStyles.identityTitle} title={title}>
        {title}
      </span>
      {detail && (
        <span className={resourceTableStyles.identityDetail} title={detail}>
          {detail}
        </span>
      )}
    </span>
  );
}

function UsageTable({
  label,
  heading,
  note,
  children,
}: {
  label: string;
  heading: string;
  note?: ReactNode;
  children: ReactNode;
}) {
  return (
    <TableSection aria-label={label}>
      <div className={styles.scroll}>
        <Table
          aria-label={label}
          className={`${resourceTableStyles.panelTable} ${resourceTableStyles.layout} ${styles.table}`}
          stickyHeader={false}
        >
          <colgroup>
            <col className={styles.nameColumn} />
          </colgroup>
          <TableHeader>
            <TableRow>
              <TableHead>{heading}</TableHead>
              {[
                t("Input tokens"),
                t("Output tokens"),
                t("Cache read"),
                t("Cache write"),
                t("Finished turns"),
                t("Reported cost"),
              ].map((label) => (
                <TableHead key={label} align="right">
                  {label}
                </TableHead>
              ))}
            </TableRow>
          </TableHeader>
          <TableBody>{children}</TableBody>
        </Table>
      </div>
      {note && <small className={styles.note}>{note}</small>}
    </TableSection>
  );
}

/** Numbers, or why there are none. Never a zero nobody reported. */
function UsageCells({
  values,
  reason,
}: {
  values?: ConversationStatsValues;
  reason?: string;
}) {
  if (!values)
    return (
      <TableCell colSpan={6}>
        <span className={styles.reason}>
          {reason ? t("Unavailable: {reason}", { reason }) : t("Loading…")}
        </span>
      </TableCell>
    );
  return (
    <>
      {[
        values.inputTokens,
        values.outputTokens,
        values.cacheReadTokens,
        values.cacheWriteTokens,
        values.finishedTurns,
      ].map((value, index) => (
        <TableCell key={index} align="right">
          <CompactNumber value={Number(value)} label={String(value)} />
        </TableCell>
      ))}
      <TableCell align="right">
        {values.costReportedTurns ? (
          <span>
            <span aria-hidden="true">$</span>
            <CompactNumber
              value={values.reportedCostUsd}
              label={`$${values.reportedCostUsd}`}
            />
          </span>
        ) : (
          <span role="img" aria-label={t("Not reported")}>
            -
          </span>
        )}
      </TableCell>
    </>
  );
}
