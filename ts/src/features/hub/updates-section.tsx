import { useCallback, useContext, useMemo, useState } from "react";
import {
  ActionMenu,
  Button,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  TableSection,
} from "@lesomnus/nox";
import { HubSession } from "#src/app/workspace-connections.ts";
import { HubError, type HubUser } from "#src/shared/api/hub.ts";
import {
  canUpdate,
  HubUpdates,
  type LeftOut,
  type NodeUpdate,
  updateOpen,
  versionName,
} from "#src/shared/api/hub-updates.ts";
import { ConfirmationDialog } from "#src/shared/components/confirmation-dialog.tsx";
import { DateTime, RelativeTime } from "#src/shared/components/date-time.tsx";
import resourceTableStyles from "#src/shared/components/resource-table.module.css";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { Icon } from "#src/shared/icons/icon.tsx";
import {
  loadState,
  useReservedHeight,
} from "#src/features/settings/use-reserved-height.ts";
import {
  leftOutText,
  startError,
  updateReason,
  updateStateText,
  updatedBy,
} from "./update-text";
import { useHubList } from "./use-hub-list";
import styles from "./hub.module.css";

const moving = (nodes: NodeUpdate[] | null) =>
  !!nodes?.some(
    ({ state, status, update }) =>
      state === "attached" &&
      (!status ||
        (updateOpen(update) && (update?.cancelling || !update?.turns))),
  );

type Asking = { node: NodeUpdate } | { everybody: boolean };

/** Which versions the nodes run, and having them update themselves. */
export function UpdatesSection({ user }: { user: HubUser }) {
  const session = useContext(HubSession);
  const origin = location.origin;
  const api = useMemo(() => new HubUpdates(origin), [origin]);
  const ask = useCallback(
    (signal: AbortSignal) => api.list(user.admin, signal),
    [api, user.admin],
  );
  const {
    list: nodes,
    error,
    reload,
    act,
    actionError,
  } = useHubList(ask, moving);
  const [asking, setAsking] = useState<Asking>();
  const [refused, setRefused] = useState("");
  const [leftOut, setLeftOut] = useState<LeftOut[]>([]);
  const element = useReservedHeight<HTMLElement>(
    "hub-updates",
    loadState(!!nodes, error),
  );
  // An older hub has none, and there is nothing to say of no nodes.
  if (nodes === null || nodes?.length === 0) return null;
  const mine = (node: NodeUpdate) => !user.admin || node.owner?.id === user.id;
  const ready = nodes?.filter(canUpdate) ?? [];
  const own = ready.filter(mine);
  const sequence = nodes?.find(
    ({ update }) => update?.batch && updateOpen(update),
  )?.update?.batch;
  const open = (next: Asking) => {
    setRefused("");
    setLeftOut([]);
    setAsking(next);
  };
  return (
    <section
      ref={element}
      className={styles.section}
      aria-labelledby="hub-updates-title"
    >
      <header className={styles.heading}>
        <div>
          <h2 id="hub-updates-title">{t("Updates of nodes")}</h2>
          <p>
            {t(
              "A node takes an update from here only if its host agreed to that. It gets the release itself, and waits for running turns.",
            )}
          </p>
        </div>
        <div className={styles.headingActions}>
          {sequence && (
            <Button
              type="button"
              onClick={() =>
                void act(sequence, () => api.cancelSequence(sequence))
              }
            >
              {t("Stop the sequence")}
            </Button>
          )}
          {own.length > 0 && (
            <Button type="button" onClick={() => open({ everybody: false })}>
              {t("Update all of mine")}
            </Button>
          )}
          {user.admin && ready.length > own.length && (
            <Button type="button" onClick={() => open({ everybody: true })}>
              {t("Update everyone's")}
            </Button>
          )}
        </div>
      </header>
      {error && <ErrorNotice error={error} local />}
      {actionError && <ErrorNotice error={actionError} local />}
      {leftOut.length > 0 && (
        <div className={styles.empty} role="status">
          {t("Left out:")}
          <ul>
            {leftOut.map((node) => (
              <li key={node.id}>{leftOutText(node)}</li>
            ))}
          </ul>
        </div>
      )}
      {!nodes ? (
        <small className={styles.empty} role="status">
          {t("Loading…")}
        </small>
      ) : (
        <TableSection>
          <Table
            className={`${resourceTableStyles.panelTable} ${resourceTableStyles.layout}`}
            aria-label={t("Updates of nodes")}
            stickyHeader={false}
          >
            <colgroup>
              <col />
              <col className={styles.versionColumn} />
              <col className={styles.nodesColumn} />
              <col className={styles.actionsColumn} />
            </colgroup>
            <TableHeader>
              <TableRow>
                <TableHead>{t("Name")}</TableHead>
                <TableHead>{t("Version")}</TableHead>
                <TableHead>{t("Last update")}</TableHead>
                <TableHead aria-label={t("Actions")} />
              </TableRow>
            </TableHeader>
            <TableBody>
              {nodes.map((node) => (
                <NodeRow
                  key={node.id}
                  node={node}
                  owner={user.admin && !mine(node)}
                  update={() => open({ node })}
                  cancel={(id) => void act(node.id, () => api.cancel(id))}
                />
              ))}
            </TableBody>
          </Table>
        </TableSection>
      )}
      {asking && (
        <ConfirmationDialog
          title={
            "node" in asking
              ? t("Update {name}", { name: asking.node.name })
              : asking.everybody
                ? t("Update everyone's nodes")
                : t("Update all your nodes")
          }
          confirmLabel={t("Update")}
          failureMessage={refused || undefined}
          execute={async () => {
            try {
              const started = await ("node" in asking
                ? api.start(asking.node.id)
                : api.startAll(asking.everybody));
              setLeftOut(started.left_out);
              return true;
            } catch (error) {
              setRefused(startError(error));
              if (error instanceof HubError && error.status === 401)
                session?.signedOut();
              return false;
            } finally {
              reload();
            }
          }}
          close={() => setAsking(undefined)}
        >
          {"node" in asking ? (
            <p>
              {asking.node.state === "attached"
                ? t(
                    "It is asked for the newest version of the channel it follows. Its Manager restarts once its running turns are over.",
                  )
                : t(
                    "It is not attached. It is asked when it comes back within a day.",
                  )}
            </p>
          ) : (
            <p>
              {t(
                "One node at a time, and none after one that fails. Nodes that are not attached are asked when they come back within a day.",
              )}
            </p>
          )}
        </ConfirmationDialog>
      )}
    </section>
  );
}

function NodeRow({
  node,
  owner,
  update: start,
  cancel,
}: {
  node: NodeUpdate;
  owner: boolean;
  update: () => void;
  cancel: (id: string) => void;
}) {
  const { status, update } = node;
  const behind = status?.outdated?.reduce((n, o) => n + o.projects, 0) ?? 0;
  const items = [];
  if (canUpdate(node))
    items.push({
      label: t("Update"),
      icon: <Icon name="refresh" aria-hidden="true" />,
      run: start,
    });
  if (
    update &&
    updateOpen(update) &&
    update.state !== "applying" &&
    !update.cancelling
  )
    items.push({
      label: t("Cancel the update"),
      icon: <Icon name="remove" aria-hidden="true" />,
      danger: true,
      run: () => cancel(update.id),
    });
  const available = status?.available && versionName(status.available);
  const reason = update && updateReason(update);
  return (
    <TableRow>
      <TableHead scope="row">
        <span className={resourceTableStyles.identity}>
          <span className={resourceTableStyles.identityTitle} title={node.name}>
            {node.name}
          </span>
          {owner && (
            <span className={resourceTableStyles.identityDetail}>
              {node.owner?.email ||
                node.owner?.name ||
                t("Administrator token")}
            </span>
          )}
          <span className={styles.detail}>
            {status ? updatedBy(status) : t("not known yet")}
          </span>
        </span>
      </TableHead>
      <TableCell>
        <span className={styles.lines}>
          <span
            title={
              node.date_seen && node.state !== "attached"
                ? t("As of when it was last attached.")
                : undefined
            }
          >
            {(status && versionName(status.running)) || "—"}
          </span>
          {available && (
            <span className={styles.detail}>
              {t("{version} is available", { version: available })}
            </span>
          )}
          {behind > 0 && (
            <span className={styles.detail}>
              {behind === 1
                ? t("1 project runs another build")
                : t("{count} projects run another build", { count: behind })}
            </span>
          )}
        </span>
      </TableCell>
      <TableCell>
        {!update ? (
          "—"
        ) : (
          <span className={styles.lines}>
            <span>
              {versionName({ version: update.to || update.target })}{" "}
              {updateStateText(node, update)}{" "}
              {update.date_finished && (
                <RelativeTime value={Date.parse(update.date_finished)} />
              )}
            </span>
            {reason && <span className={styles.detail}>{reason}</span>}
            {updateOpen(update) && update.state !== "applying" && (
              <span className={styles.detail}>
                {t("Until")}{" "}
                <DateTime
                  value={Date.parse(update.date_expires)}
                  showOffset={false}
                />
              </span>
            )}
          </span>
        )}
      </TableCell>
      <TableCell className={resourceTableStyles.rowActionCell}>
        {items.length > 0 && (
          <ActionMenu
            label={t("Update controls for {name}", { name: node.name })}
            triggerClassName={resourceTableStyles.rowActionTrigger}
            motion={{ from: "top-right", effect: "reveal" }}
            items={items}
          />
        )}
      </TableCell>
    </TableRow>
  );
}
