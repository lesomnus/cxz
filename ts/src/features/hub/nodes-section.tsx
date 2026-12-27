import { useContext, useEffect, useMemo, useRef, useState } from "react";
import { useNavigate } from "@tanstack/react-router";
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
import { useRouteConnections, useWorkspaceRoute } from "#src/app/router.tsx";
import { HubSession } from "#src/app/workspace-connections.ts";
import { connectionProblemMessage } from "#src/shared/api/connection-state.ts";
import {
  HubError,
  type HubNode,
  HubNodes,
  type HubUser,
  listIsBehind,
} from "#src/shared/api/hub.ts";
import { ConfirmationDialog } from "#src/shared/components/confirmation-dialog.tsx";
import { RelativeTime } from "#src/shared/components/date-time.tsx";
import resourceTableStyles from "#src/shared/components/resource-table.module.css";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { Icon } from "#src/shared/icons/icon.tsx";
import { RouteLink } from "#src/shared/navigation/route-link.tsx";
import { NodeJoinDialog } from "./node-join-dialog";
import { NodeRenameDialog } from "./node-rename-dialog";
import { useHubNodes } from "./use-hub-nodes";
import {
  loadState,
  useReservedHeight,
} from "#src/features/settings/use-reserved-height.ts";
import styles from "./hub.module.css";

/** The machines a person attached to the hub, and for its administrators everybody's. */
export function NodesSection({
  user,
  hold,
}: {
  user: HubUser;
  /** Keeps this mounted while a dialog tells something it will not tell again. */
  hold?: (held: boolean) => void;
}) {
  const session = useContext(HubSession);
  const connections = useRouteConnections();
  const navigate = useNavigate();
  const { conn } = useWorkspaceRoute();
  const origin = location.origin;
  const api = useMemo(() => new HubNodes(origin), [origin]);
  const [joining, setJoining] = useState<{ node?: HubNode }>();
  const [issued, setIssued] = useState(false);
  const [renaming, setRenaming] = useState<HubNode>();
  const [removing, setRemoving] = useState<HubNode>();
  const [removeError, setRemoveError] = useState("");
  const failed = (error: unknown) => {
    if (error instanceof HubError && error.status === 401) session?.signedOut();
  };
  const { nodes, error, reload } = useHubNodes(
    api,
    user.admin,
    !!joining && issued,
    failed,
  );
  const own = useMemo(
    () =>
      user.admin ? nodes?.filter((node) => node.owner?.id === user.id) : nodes,
    [nodes, user],
  );

  // Asked for once per change: a node the configuration took the name of stays
  // out of the list however often it is asked for.
  const asked = useRef("");
  const change = own
    ?.filter((node) => node.state !== "pending")
    .map((node) => `${node.id}=${node.name}`)
    .sort()
    .join();
  const refresh = session?.refreshConnections;
  useEffect(() => {
    if (!own || change === undefined || !refresh) return;
    if (!listIsBehind(own, connections)) {
      asked.current = "";
      return;
    }
    const key = `behind:${change}`;
    if (asked.current === key) return;
    asked.current = key;
    void refresh().catch(() => {
      asked.current = "";
    });
  }, [own, change, connections, refresh]);

  const held = !!joining;
  useEffect(() => {
    if (!held) return;
    hold?.(true);
    return () => hold?.(false);
  }, [held, hold]);

  const element = useReservedHeight<HTMLElement>(
    "hub-nodes",
    loadState(!!own, error),
  );
  return (
    <section
      ref={element}
      className={styles.section}
      aria-labelledby="hub-nodes-title"
    >
      <header className={styles.heading}>
        <div>
          <h2 id="hub-nodes-title">{t("Your nodes")}</h2>
          <p>
            {t("Machines you attached to this hub. Only you can open them.")}
          </p>
        </div>
        <Button
          type="button"
          onClick={() => {
            setIssued(false);
            setJoining({});
          }}
        >
          {t("Add node")}
        </Button>
      </header>
      {error && <ErrorNotice error={error} local />}
      <NodesTable
        label={t("Your nodes")}
        nodes={own}
        empty={t("No nodes yet.")}
        actions={(node) => [
          {
            label: t("Rename"),
            icon: <Icon name="rename" aria-hidden="true" />,
            run: () => setRenaming(node),
          },
          {
            label: t("New join token"),
            icon: <Icon name="refresh" aria-hidden="true" />,
            run: () => {
              setIssued(false);
              setJoining({ node });
            },
          },
          removal(node),
        ]}
      />
      {user.admin && (
        <>
          <header className={styles.heading}>
            <div>
              <h2>{t("Everyone's nodes")}</h2>
              <p>
                {t(
                  "Administrators can remove a node. Only its owner can open it.",
                )}
              </p>
            </div>
          </header>
          <NodesTable
            label={t("Everyone's nodes")}
            nodes={nodes}
            empty={t("No nodes yet.")}
            owners
            actions={(node) => [removal(node)]}
          />
        </>
      )}
      {joining && (
        <NodeJoinDialog
          api={api}
          origin={origin}
          node={joining.node}
          nodes={own ?? []}
          issued={() => {
            setIssued(true);
            reload();
          }}
          failed={failed}
          open={async (node) => {
            setJoining(undefined);
            await refresh?.().catch(() => {});
            await navigate({ to: "/session", search: { conn: node.id } });
          }}
          close={() => setJoining(undefined)}
        />
      )}
      {renaming && (
        <NodeRenameDialog
          node={renaming}
          failed={failed}
          rename={async (name) => {
            // An address with the old name names nothing once the list is asked
            // for again, which may be at any moment from here on.
            if (conn === `@${renaming.name}`)
              await navigate({
                to: "/setting/connection",
                search: { conn: renaming.id },
                replace: true,
              });
            await api.rename(renaming.id, name);
            reload();
          }}
          close={() => setRenaming(undefined)}
        />
      )}
      {removing && (
        <ConfirmationDialog
          title={t("Remove node")}
          confirmLabel={t("Remove")}
          failureMessage={removeError || undefined}
          execute={async () => {
            try {
              await api.remove(removing.id);
            } catch (error) {
              // Somebody else removed it first, which is what was asked for.
              if (!(error instanceof HubError && error.status === 404)) {
                setRemoveError(
                  error instanceof Error ? error.message : String(error),
                );
                failed(error);
                return false;
              }
            }
            // The address must not go on naming a connection that is gone.
            if (conn === removing.id || conn === `@${removing.name}`)
              await navigate({
                to: "/setting/connection",
                search: {},
                replace: true,
              });
            reload();
            return true;
          }}
          close={() => setRemoving(undefined)}
        >
          {t(
            "Remove {name}? Its connection ends now, and it has to be added and joined again to come back. Nothing on the machine is deleted.",
            { name: removing.name },
          )}
        </ConfirmationDialog>
      )}
    </section>
  );

  function removal(node: HubNode) {
    return {
      label: t("Remove"),
      icon: <Icon name="remove" aria-hidden="true" />,
      danger: true,
      run: () => {
        setRemoveError("");
        setRemoving(node);
      },
    };
  }
}

function NodesTable({
  label,
  nodes,
  empty,
  owners = false,
  actions,
}: {
  label: string;
  nodes?: readonly HubNode[];
  empty: string;
  owners?: boolean;
  actions: (node: HubNode) => {
    label: string;
    danger?: boolean;
    run: () => void;
  }[];
}) {
  if (!nodes)
    return (
      <small className={styles.empty} role="status">
        {t("Loading…")}
      </small>
    );
  if (!nodes.length) return <small className={styles.empty}>{empty}</small>;
  return (
    <TableSection>
      <Table
        className={`${resourceTableStyles.panelTable} ${resourceTableStyles.layout}`}
        aria-label={label}
        stickyHeader={false}
      >
        <colgroup>
          <col />
          <col className={styles.stateColumn} />
          <col className={styles.dateColumn} />
          <col className={styles.actionsColumn} />
        </colgroup>
        <TableHeader>
          <TableRow>
            <TableHead>{t("Name")}</TableHead>
            <TableHead>{t("State")}</TableHead>
            <TableHead>{t("Last attached")}</TableHead>
            <TableHead aria-label={t("Actions")} />
          </TableRow>
        </TableHeader>
        <TableBody>
          {nodes.map((node) => (
            <TableRow key={node.id}>
              <TableHead scope="row">
                <span className={resourceTableStyles.identity}>
                  {owners || node.state === "pending" ? (
                    <span
                      className={resourceTableStyles.identityTitle}
                      title={node.name}
                    >
                      {node.name}
                    </span>
                  ) : (
                    <RouteLink
                      className={styles.name}
                      to="/session"
                      search={{ conn: node.id }}
                    >
                      {node.name}
                    </RouteLink>
                  )}
                  {owners && (
                    <span
                      className={resourceTableStyles.identityDetail}
                      title={
                        node.owner?.email || node.owner?.name || node.owner?.id
                      }
                    >
                      {node.owner?.email ||
                        node.owner?.name ||
                        t("Administrator token")}
                    </span>
                  )}
                </span>
              </TableHead>
              <TableCell>
                <NodeState state={node.state} />
              </TableCell>
              <TableCell>
                {node.date_last_attached ? (
                  <RelativeTime value={Date.parse(node.date_last_attached)} />
                ) : (
                  "—"
                )}
              </TableCell>
              <TableCell className={resourceTableStyles.rowActionCell}>
                <ActionMenu
                  label={t("Controls for {name}", { name: node.name })}
                  triggerClassName={resourceTableStyles.rowActionTrigger}
                  motion={{ from: "top-right", effect: "reveal" }}
                  items={actions(node)}
                />
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </TableSection>
  );
}

function NodeState({ state }: { state: HubNode["state"] }) {
  switch (state) {
    case "pending":
      return (
        <span title={t("No machine has used its join token yet.")}>
          {t("not joined yet")}
        </span>
      );
    case "attached":
      return <span>{t("attached")}</span>;
    case "detached":
      return (
        <span title={connectionProblemMessage("detached")}>
          {t("not attached")}
        </span>
      );
    case "suspended":
      return (
        <span
          title={t(
            "Its owner may no longer sign in to this hub. Nothing is deleted, and it can attach again once they may.",
          )}
        >
          {t("suspended")}
        </span>
      );
  }
}
