import { useEffect, useState } from "react";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  ActionMenu,
  Button,
  Switch,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  TableSection,
} from "@lesomnus/nox";
import {
  McpKind,
  type McpConnectionList,
  type McpEntry,
  type McpServerList,
} from "#gen/cxz/mcp_pb";
import { ProjectActivations } from "#src/features/settings/components/project-activations.tsx";
import {
  SettingsList,
  SettingsListNote,
  SettingsRowName,
} from "#src/features/settings/components/settings-table.tsx";
import {
  loadState,
  useReservedHeight,
} from "#src/features/settings/use-reserved-height.ts";
import { SettingsTopicSection } from "#src/features/settings/components/settings-topic-section.tsx";
import type { Connection } from "#src/shared/api/connection.ts";
import { projectId } from "#src/shared/api/project-id.ts";
import { useResourceInventory } from "#src/shared/api/resource-inventory.ts";
import { ConfirmationDialog } from "#src/shared/components/confirmation-dialog.tsx";
import resourceTableStyles from "#src/shared/components/resource-table.module.css";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { errorNotificationOptions } from "#src/shared/errors/error-notification.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import { Icon } from "#src/shared/icons/icon.tsx";
import { McpConnections, type McpTarget } from "./mcp-connections";
import { detailOf, projectServers } from "./mcp-data";
import { McpLogsDialog } from "./mcp-logs-dialog";
import { McpServerDialog } from "./mcp-server-dialog";
import styles from "./mcp.module.css";

const message = (error: unknown) => ConnectError.from(error).rawMessage;
// Failures are shown here, where somebody is looking.
const attended = errorNotificationOptions(false);

/** What was read for one project, or for none. */
type Read<T> = { project: string; value?: T; error?: unknown };

/** The MCP servers of the selected connection's Manager, and who has which. */
export function McpSettings({ c }: { c: Connection }) {
  useLocale();
  const inventory = useResourceInventory(c);
  const [chosen, choose] = useState("");
  const project =
    inventory.projects.find((item) => projectId(item) === chosen) ??
    inventory.projects[0];
  const scope = project ? projectId(project) : "";
  const [listing, setListing] = useState<Read<McpServerList>>();
  const [running, setRunning] = useState<Read<McpConnectionList>>();
  const [reading, setReading] = useState(false);
  const [turn, setTurn] = useState(0);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const [editing, setEditing] = useState<{ entry?: McpEntry }>();
  const [removing, setRemoving] = useState<McpEntry>();
  const [removeError, setRemoveError] = useState("");
  const [log, setLog] = useState<McpTarget>();

  // Nothing tells of a change, so both are read again after each one here and
  // on request. The project's container answers the second, which may take long
  // and must not hold up the first.
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    const options = { signal, ...attended };
    c.mcpServers.list({ in: scope }, options).then(
      (value) => !signal.aborted && setListing({ project: scope, value }),
      (error) =>
        !signal.aborted &&
        // What was read before still says more than nothing.
        setListing((last) => ({
          project: scope,
          value: last?.project === scope ? last.value : undefined,
          error,
        })),
    );
    if (scope) {
      setReading(true);
      c.mcpConnections
        .list({ project: scope }, options)
        .then(
          (value) => !signal.aborted && setRunning({ project: scope, value }),
          (error) => !signal.aborted && setRunning({ project: scope, error }),
        )
        .finally(() => !signal.aborted && setReading(false));
    }
    return () => controller.abort();
  }, [c, scope, turn]);
  const refresh = () => setTurn((turn) => turn + 1);

  const unsupported =
    !!listing?.error &&
    ConnectError.from(listing.error).code === Code.Unimplemented;
  // The registrations are the same for each project; its decisions are not.
  const servers = listing?.value?.entries;
  const decided = listing?.project === scope ? servers : undefined;
  const connections = running?.project === scope ? running : undefined;

  /** What a change answers with is not this project's view. */
  function saved(reply: { message?: string; status?: string }) {
    setNotice(reply.message || reply.status || "");
    refresh();
  }
  async function act(
    key: string,
    run: () => Promise<{ message?: string; status?: string }>,
  ) {
    if (busy) return;
    setBusy(key);
    setError("");
    setNotice("");
    try {
      saved(await run());
    } catch (error) {
      setError(message(error));
    } finally {
      setBusy("");
    }
  }

  const element = useReservedHeight<HTMLElement>(
    `mcp ${c.baseUrl}`,
    loadState(unsupported || !!servers, listing?.error),
    700,
  );

  return (
    <SettingsTopicSection
      ref={element}
      topic="mcp"
      title={t("MCP servers")}
      summary={t("MCP servers registered at this Manager, for its projects.")}
    >
      {unsupported ? (
        <SettingsListNote>
          {t("This Manager does not offer its MCP servers. Update cxz there.")}
        </SettingsListNote>
      ) : (
        <>
          <SettingsList
            id="mcp-servers"
            title={t("Servers")}
            summary={t(
              "Sessions see a change from their next agent start. A running agent is never restarted.",
            )}
            action={
              <Button
                type="button"
                disabled={!servers}
                onClick={() => setEditing({})}
              >
                {t("Add server")}
              </Button>
            }
          >
            {!!listing?.error && (
              <ErrorNotice error={message(listing.error)} local />
            )}
            {error && <ErrorNotice error={error} local />}
            {notice && <SettingsListNote>{notice}</SettingsListNote>}
            {listing?.value && !listing.value.keeps && (
              <SettingsListNote>
                {t(
                  "This Manager would drop the stored values of a server that is edited. Update cxz there to edit one here.",
                )}
              </SettingsListNote>
            )}
            {!servers ? (
              !listing?.error && (
                <SettingsListNote>{t("Loading…")}</SettingsListNote>
              )
            ) : !servers.length ? (
              <SettingsListNote>{t("No MCP servers yet.")}</SettingsListNote>
            ) : (
              <TableSection>
                <Table
                  className={`${resourceTableStyles.panelTable} ${resourceTableStyles.layout}`}
                  aria-label={t("MCP servers")}
                  stickyHeader={false}
                >
                  <colgroup>
                    <col />
                    <col className={styles.defaultColumn} />
                    <col className={styles.actionsColumn} />
                  </colgroup>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t("Name")}</TableHead>
                      <TableHead>{t("Default")}</TableHead>
                      <TableHead aria-label={t("Actions")} />
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {servers.map((entry) => {
                      const { id, server } = entry;
                      const name = server?.name || id;
                      return (
                        <TableRow key={id}>
                          <SettingsRowName
                            name={name}
                            detail={detailOf(entry)}
                          />
                          <TableCell>
                            <Switch
                              label={t("{name} on by default", { name })}
                              checked={!!server?.enabled}
                              pending={busy === `default:${id}`}
                              onChange={(enabled) =>
                                void act(`default:${id}`, () =>
                                  c.mcpServers.setDefault(
                                    { id, enabled },
                                    attended,
                                  ),
                                )
                              }
                            />
                          </TableCell>
                          <TableCell
                            className={resourceTableStyles.rowActionCell}
                          >
                            {server?.kind !== McpKind.BUILTIN && (
                              <ActionMenu
                                label={t("Controls for {name}", { name })}
                                triggerClassName={
                                  resourceTableStyles.rowActionTrigger
                                }
                                motion={{ from: "top-right", effect: "reveal" }}
                                items={[
                                  ...(listing?.value?.keeps
                                    ? [
                                        {
                                          label: t("Edit"),
                                          icon: (
                                            <Icon
                                              name="settings-file"
                                              aria-hidden="true"
                                            />
                                          ),
                                          run: () => setEditing({ entry }),
                                        },
                                      ]
                                    : []),
                                  {
                                    label: t("Remove"),
                                    icon: (
                                      <Icon name="remove" aria-hidden="true" />
                                    ),
                                    danger: true,
                                    run: () => {
                                      setRemoveError("");
                                      setRemoving(entry);
                                    },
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
          </SettingsList>
          {!!servers?.length && (
            <>
              <ProjectActivations
                id="mcp-project"
                summary={t(
                  "A project follows the default until it decides for itself. All of its sessions and agents have the same servers.",
                )}
                projects={inventory.projects}
                project={project}
                chooseProject={choose}
                loading={inventory.loading.projects}
                items={decided && projectServers(decided)}
                busy={busy.replace(/^project:/, "")}
                decide={({ id }, enabled) =>
                  void act(`project:${id}`, () =>
                    enabled === undefined
                      ? c.mcpServers.clear({ id, in: scope }, attended)
                      : c.mcpServers.enable(
                          { id, in: scope, enabled },
                          attended,
                        ),
                  )
                }
              />
              {project && decided && (
                <McpConnections
                  entries={decided}
                  connections={connections?.value?.connections}
                  message={connections?.value?.message}
                  error={
                    connections?.error ? message(connections.error) : undefined
                  }
                  reading={reading}
                  refresh={refresh}
                  logs={setLog}
                  reconnect={({ session, id }) =>
                    void act(`reconnect:${id}`, () =>
                      c.sessions.restartMcp(
                        {
                          ref: { key: { case: "runtimeId", value: session } },
                          id,
                        },
                        attended,
                      ),
                    )
                  }
                />
              )}
            </>
          )}
        </>
      )}
      {editing && (
        <McpServerDialog
          entry={editing.entry}
          taken={(id) => !!servers?.some((entry) => entry.id === id)}
          store={async (request) => {
            try {
              saved(await c.mcpServers.put(request, attended));
            } catch (error) {
              throw new Error(message(error));
            }
          }}
          close={() => setEditing(undefined)}
        />
      )}
      {log && (
        <McpLogsDialog
          c={c}
          {...log}
          name={
            servers?.find((entry) => entry.id === log.id)?.server?.name ||
            log.id
          }
          close={() => setLog(undefined)}
        />
      )}
      {removing && (
        <ConfirmationDialog
          title={t("Remove MCP server")}
          confirmLabel={t("Remove")}
          failureMessage={removeError || undefined}
          execute={async () => {
            try {
              saved(await c.mcpServers.remove({ id: removing.id }, attended));
              return true;
            } catch (error) {
              setRemoveError(message(error));
              return false;
            }
          }}
          close={() => setRemoving(undefined)}
        >
          {t(
            "Remove {name}? Its definition, its stored values and what projects decided about it are deleted, which cannot be undone. Running agents keep it until they restart.",
            { name: removing.server?.name || removing.id },
          )}
        </ConfirmationDialog>
      )}
    </SettingsTopicSection>
  );
}
