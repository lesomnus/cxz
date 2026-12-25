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
import { McpKind, type McpConnection, type McpEntry } from "#gen/cxz/mcp_pb";
import {
  SettingsList,
  SettingsListNote,
  SettingsRowName,
} from "#src/features/settings/components/settings-table.tsx";
import resourceTableStyles from "#src/shared/components/resource-table.module.css";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { Icon } from "#src/shared/icons/icon.tsx";
import { agentHolds, stateName, waitingFor } from "./mcp-data";
import styles from "./mcp.module.css";

export type McpTarget = { session: string; title: string; id: string };

/** What the project's sessions run, which is what they started with. */
export function McpConnections({
  entries,
  connections,
  message,
  error,
  reading,
  refresh,
  logs,
  reconnect,
}: {
  entries: readonly McpEntry[];
  connections?: readonly McpConnection[];
  message?: string;
  error?: string;
  reading: boolean;
  refresh: () => void;
  logs: (target: McpTarget) => void;
  reconnect: (target: McpTarget) => void;
}) {
  const nameOf = (id: string) =>
    entries.find((entry) => entry.id === id)?.server?.name || id;
  return (
    <SettingsList
      id="mcp-sessions"
      title={t("In its sessions")}
      summary={t(
        "What the project's running agents started with. Saved changes wait for their next start.",
      )}
      action={
        <Button
          type="button"
          loading={reading}
          disabled={reading}
          onClick={refresh}
        >
          {t("Refresh")}
        </Button>
      }
    >
      {error && <ErrorNotice error={error} local />}
      {message && <SettingsListNote>{message}</SettingsListNote>}
      {!connections
        ? reading && <SettingsListNote>{t("Loading…")}</SettingsListNote>
        : !connections.length &&
          !message && (
            <SettingsListNote>{t("No agent is running.")}</SettingsListNote>
          )}
      {connections?.map((connection) => {
        const { session } = connection;
        const title = connection.title || session;
        const servers = Object.entries(connection.servers).sort(([a], [b]) =>
          a.localeCompare(b),
        );
        return (
          <section key={session} className={styles.session} aria-label={title}>
            <h3>{title}</h3>
            {connection.pending && (
              <p className={styles.pending} role="status">
                {pendingText(connection, entries, nameOf)}
              </p>
            )}
            {!servers.length ? (
              <p>{t("It started without MCP servers.")}</p>
            ) : (
              <TableSection>
                <Table
                  className={`${resourceTableStyles.panelTable} ${resourceTableStyles.layout}`}
                  aria-label={t("MCP servers of {name}", { name: title })}
                  stickyHeader={false}
                >
                  <colgroup>
                    <col />
                    <col className={styles.stateColumn} />
                    <col className={styles.actionsColumn} />
                  </colgroup>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t("Name")}</TableHead>
                      <TableHead>{t("State")}</TableHead>
                      <TableHead aria-label={t("Actions")} />
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {servers.map(([id, state]) => {
                      const name = nameOf(id);
                      const target = { session, title, id };
                      const builtin = entries.some(
                        (entry) =>
                          entry.id === id &&
                          entry.server?.kind === McpKind.BUILTIN,
                      );
                      return (
                        <TableRow key={id}>
                          <SettingsRowName name={name} detail={id} />
                          <TableCell>{stateName(state)}</TableCell>
                          <TableCell
                            className={resourceTableStyles.rowActionCell}
                          >
                            {!agentHolds(state) && (
                              <ActionMenu
                                label={t("Controls for {name}", { name })}
                                triggerClassName={
                                  resourceTableStyles.rowActionTrigger
                                }
                                motion={{ from: "top-right", effect: "reveal" }}
                                items={[
                                  ...(builtin
                                    ? []
                                    : [
                                        {
                                          label: t("View log"),
                                          icon: (
                                            <Icon
                                              name="logs"
                                              aria-hidden="true"
                                            />
                                          ),
                                          run: () => logs(target),
                                        },
                                      ]),
                                  {
                                    label: t("Reconnect"),
                                    icon: (
                                      <Icon name="restart" aria-hidden="true" />
                                    ),
                                    run: () => reconnect(target),
                                  },
                                ]}
                              />
                            )}
                          </TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
              </TableSection>
            )}
          </section>
        );
      })}
    </SettingsList>
  );
}

function pendingText(
  connection: McpConnection,
  entries: readonly McpEntry[],
  nameOf: (id: string) => string,
) {
  const { adds, drops } = waitingFor(connection, entries);
  const list = (ids: string[]) => ids.map(nameOf).join(", ");
  const parts = [
    adds.length && t("adds {names}", { names: list(adds) }),
    drops.length && t("drops {names}", { names: list(drops) }),
  ].filter(Boolean);
  return parts.length
    ? t("The next agent start {changes}.", { changes: parts.join(", ") })
    : t("The next agent start takes a changed definition.");
}
