import {
  useContext,
  useEffect,
  useMemo,
  useState,
  useSyncExternalStore,
  type ComponentProps,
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
import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { AccountSchema } from "#gen/cxz/account_pb";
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
import { HubError, HubNodes, isAttached } from "#src/shared/api/hub.ts";
import type { Connection } from "#src/shared/api/connection.ts";
import { errorNotificationOptions } from "#src/shared/errors/error-notification.ts";
import { ask } from "#src/features/settings/installation.ts";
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
  accountNodes,
  AccountsOmitted,
  mergeAccountUsage,
  mergeInstallations,
  sortAccountUsage,
  sumUsage,
  undistinguished,
  usageInstallations,
  type AccountUsage,
  type AccountUsageColumn,
  type AccountUsageRow,
  type AccountUsageSort,
  type InstallationAccounts,
  type InstallationAnswer,
} from "./usage-aggregate";
import {
  usageProblemMessage,
  UsageReads,
  type UsageRead,
  type UsageSource,
} from "./usage-reads";
import styles from "./all-connections-usage.module.css";

const TIMEOUT_MS = 20_000;
// No total is shown for a connection until it is known whether it is another's.
const IDENTITY_TIMEOUT_MS = 10_000;
// An account list and then the usage of each account.
const ACCOUNTS_TIMEOUT_MS = 35_000;
const PERIOD_MS = 30n * 86_400_000n;
const cachePrefix = "usage/all/";

/** Empty from an installation that has no id: it is older than there were any. */
async function readInstallation(c: Connection, signal: AbortSignal) {
  const answer = await ask(
    c.installation.version(
      {},
      {
        signal,
        timeoutMs: IDENTITY_TIMEOUT_MS,
        ...errorNotificationOptions(false),
      },
    ),
  );
  return answer.kind === "ready" ? answer.value.installationId : "";
}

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
  if (!reply.total) throw noUsage();
  return reply;
}

const noUsage = () => new Error(t("The answer has no usage in it."));

/** One question for all accounts, where the installation understands it. */
async function readAccounts(
  c: Connection,
  range: { fromMs: bigint; toMs: bigint },
  signal: AbortSignal,
): Promise<InstallationAccounts> {
  const all = await c.reads.read(
    `${cachePrefix}accounts`,
    USAGE_TTL,
    (signal) => readUsage(c, { ...range, byAccount: true }, signal),
    signal,
  );
  if (all.byAccount)
    return {
      omitted: all.accountsOmitted,
      accounts: all.accounts.map(({ account, total }) => ({
        account: account ?? create(AccountSchema),
        values: total,
        problem: total ? undefined : noUsage(),
      })),
    };
  return { accounts: await readEachAccount(c, range, signal), omitted: 0 };
}

/** A manager from before that question is asked for each account by itself. */
async function readEachAccount(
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
  installations: readonly { id: string }[],
  reads: ReadonlyMap<string, UsageRead<ConversationStatsReply>>,
): UsagePanelRead {
  return useMemo(() => {
    const rows = installations.flatMap(({ id }) => reads.get(id) ?? []);
    return {
      data: sumUsage(rows.flatMap(({ data }) => (data ? [data] : []))),
      loading: rows.some(({ loading }) => loading),
      fromCache: false,
    };
  }, [installations, reads]);
}

/**
 * Which accounts of its nodes the hub keeps, by the node's id. Undefined until
 * it said, and with a problem when it does not. A gateway without nodes attached
 * is not asked.
 */
function useKeptAccounts(attached: boolean, version: number) {
  const [read, setRead] = useState<{
    /** Accounts are told apart only once it is known which are one. */
    pending: boolean;
    kept?: ReadonlyMap<string, ReadonlySet<string>>;
    problem?: unknown;
  }>({ pending: attached });
  useEffect(() => {
    if (!attached) return;
    const controller = new AbortController();
    new HubNodes(location.origin)
      .list(
        false,
        AbortSignal.any([controller.signal, AbortSignal.timeout(TIMEOUT_MS)]),
      )
      .then(
        (nodes) =>
          setRead({
            pending: false,
            kept: new Map(
              nodes.flatMap(({ id, kept_accounts }) =>
                kept_accounts ? [[id, new Set(kept_accounts)]] : [],
              ),
            ),
          }),
        (problem: unknown) => {
          if (controller.signal.aborted) return;
          // A gateway of one owner has gateways attached and keeps no accounts.
          setRead(
            problem instanceof HubError && problem.status === 404
              ? { pending: false }
              : { pending: false, problem },
          );
        },
      );
    return () => controller.abort();
  }, [attached, version]);
  return read;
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
  const identities = useUsageReads(
    sources,
    String(round.version),
    IDENTITY_TIMEOUT_MS,
    (c, signal) =>
      c.reads.read(
        // Not a report: Refresh asks for the numbers again, not for whose.
        "installation-id",
        ACCOUNT_INFO_TTL,
        (signal) => readInstallation(c, signal),
        signal,
      ),
  );
  const asked = useUsageReads(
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
  // An answer counts once it is known whose it is.
  const recent = useMemo(
    () =>
      new Map(
        [...asked].map(([id, read]) => {
          const identity = identities.get(id);
          const known =
            identity?.data !== undefined || identity?.problem !== undefined;
          return [id, read.data && !known ? { loading: true } : read];
        }),
      ),
    [asked, identities],
  );
  const installations = useMemo(
    () =>
      mergeInstallations(sources, (id): InstallationAnswer => {
        const read = recent.get(id);
        return {
          installation: identities.get(id)?.data,
          state: read?.data
            ? "answered"
            : read && read.problem !== undefined
              ? "failed"
              : "waiting",
        };
      }),
    [sources, recent, identities],
  );
  // What did not answer the first question is not asked the others.
  const answered = useMemo(
    () => installations.filter(({ id }) => recent.get(id)?.data),
    [installations, recent],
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
  const recentTotal = useCombined(installations, recent);
  const days = useCombined(answered, history);
  const rows = installations.map((source) => ({
    ...source,
    installation: identities.get(source.id)?.data,
    name: source.aliases.join(", "),
    recent: recent.get(source.id) ?? { loading: true },
    history: history.get(source.id),
    accounts: accounts.get(source.id),
  }));
  const problems = rows.filter(({ recent }) => recent.problem !== undefined);
  const waiting = rows.filter(
    ({ recent }) => !recent.data && recent.problem === undefined,
  );
  const ambiguous = undistinguished(rows.filter(({ recent }) => recent.data));
  const undated = rows.filter(({ history }) => history?.problem !== undefined);
  const hub = useKeptAccounts(entries.some(isAttached), round.version);
  const [sort, setSort] = useState<AccountUsageSort>({
    by: "account",
    descending: false,
  });
  const accountRows = useMemo(() => {
    const nodeOf = new Map(entries.map(({ handle, id }) => [handle, id]));
    return mergeAccountUsage(
      installations.map(({ id, aliases, handles }) => ({
        connection: aliases.join(", "),
        answer: hub.pending ? undefined : accounts.get(id)?.data,
        // One that did not answer the first question was not asked this one.
        problem: recent.get(id)?.problem ?? accounts.get(id)?.problem,
        kept: handles
          .map((handle) => hub.kept?.get(nodeOf.get(handle) ?? ""))
          .find((kept) => kept),
      })),
    );
  }, [entries, installations, accounts, recent, hub]);
  const sortedRows = useMemo(
    () => sortAccountUsage(accountRows, sort),
    [accountRows, sort],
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
          {ambiguous.length > 0 && (
            <p>
              {t(
                "Without an installation ID: {names}. If two connections lead to one of these, it is counted twice. A newer cxz reports the ID.",
                { names: names(ambiguous) },
              )}
            </p>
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
        nodes
        sort={sort}
        onSort={setSort}
        note={
          <>
            {t(
              "An account kept at the hub is one row over all of its nodes. Any other is its node's own and is not added to others, even under the same name.",
            )}
            {hub.problem !== undefined && (
              <span role="alert">
                {t(
                  "The hub did not say which accounts it keeps, so some may be listed for each node: {reason}",
                  { reason: usageProblemMessage(hub.problem) },
                )}
              </span>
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
            {rows.map(
              ({ id, name, accounts }) =>
                !!accounts?.data?.omitted && (
                  <span key={id}>
                    {t("{name} has {count} more accounts than are listed.", {
                      name,
                      count: accounts.data.omitted,
                    })}
                  </span>
                ),
            )}
            {(hub.pending ||
              rows.some(({ accounts }) => accounts?.loading)) && (
              <span>{t("Loading…")}</span>
            )}
          </>
        }
      >
        {sortedRows.map((row) => (
          <TableRow
            key={JSON.stringify([
              row.kept,
              row.account.agent,
              row.kept && row.account.loginIdentity
                ? row.account.loginIdentity
                : [
                    ...row.counted,
                    ...row.missing.map(({ connection }) => connection),
                  ][0],
              row.account.id.length ? key(row.account.id) : row.account.alias,
            ])}
            data-incomplete={row.missing.length > 0 || undefined}
          >
            <TableHead scope="row">
              <Identity
                title={
                  row.account.name ||
                  row.account.alias ||
                  t("No registered account")
                }
                detail={accountDetail(row)}
                note={accountIncomplete(row)}
              />
            </TableHead>
            <TableCell align="right">
              {row.counted.length === accountNodes(row)
                ? row.counted.length
                : `${row.counted.length} / ${accountNodes(row)}`}
            </TableCell>
            <UsageCells
              values={row.values}
              reason={row.missing
                .map(({ problem }) => missingReason(problem))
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

function missingReason(problem: unknown) {
  return problem instanceof AccountsOmitted
    ? t("It has {count} more accounts than it lists.", { count: problem.count })
    : usageProblemMessage(problem);
}

function accountDetail({
  account,
  kept,
  counted,
  missing,
  waiting,
}: AccountUsageRow) {
  const names = [
    ...counted,
    ...missing.map(({ connection }) => connection),
    ...waiting,
  ].join(" + ");
  return [account.agent, kept ? names : t("Only on {name}", { name: names })]
    .filter(Boolean)
    .join(" · ");
}

/** Said of a number that is there. Without one, its place says why. */
function accountIncomplete(row: AccountUsageRow) {
  if (!row.values || !row.missing.length) return;
  return t("Incomplete: {count} of {total} nodes, without {names}", {
    count: row.counted.length,
    total: accountNodes(row),
    names: row.missing.map(({ connection }) => connection).join(", "),
  });
}

function Identity({
  title,
  detail,
  note,
}: {
  title: string;
  detail?: string;
  note?: string;
}) {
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
      {note && <span className={styles.incomplete}>{note}</span>}
    </span>
  );
}

function UsageTable({
  label,
  heading,
  nodes = false,
  sort,
  onSort,
  note,
  children,
}: {
  label: string;
  heading: string;
  /** A column for how many nodes a row is of. */
  nodes?: boolean;
  /** With `onSort`, the headings sort. */
  sort?: AccountUsageSort;
  onSort?: (sort: AccountUsageSort) => void;
  note?: ReactNode;
  children: ReactNode;
}) {
  const columns: [AccountUsageColumn, string][] = [
    ...(nodes ? [["nodes", t("Nodes")] as [AccountUsageColumn, string]] : []),
    ["inputTokens", t("Input tokens")],
    ["outputTokens", t("Output tokens")],
    ["cacheReadTokens", t("Cache read")],
    ["cacheWriteTokens", t("Cache write")],
    ["finishedTurns", t("Finished turns")],
    ["reportedCostUsd", t("Reported cost")],
  ];
  const headingOf = (by: AccountUsageColumn, label: string) => {
    const align: ComponentProps<typeof TableHead>["align"] =
      by === "account" ? undefined : "right";
    if (!onSort)
      return (
        <TableHead key={by} align={align}>
          {label}
        </TableHead>
      );
    const active = sort?.by === by;
    return (
      <TableHead
        key={by}
        align={align}
        aria-sort={
          active ? (sort.descending ? "descending" : "ascending") : undefined
        }
      >
        <button
          type="button"
          className={styles.sort}
          // The most first, but names from the beginning.
          onClick={() =>
            onSort({
              by,
              descending: active ? !sort.descending : by !== "account",
            })
          }
        >
          {label}
          <span aria-hidden="true" className={styles.sortMark}>
            {active && (sort.descending ? "↓" : "↑")}
          </span>
        </button>
      </TableHead>
    );
  };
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
              {headingOf("account", heading)}
              {columns.map(([by, label]) => headingOf(by, label))}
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
