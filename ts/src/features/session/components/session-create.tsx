import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import {
  ConnectionScope,
  useResourceRoutes,
} from "#src/shared/navigation/resource-route.ts";
import { projectId, projectRef } from "#src/shared/api/project-id.ts";
import { useContext, useEffect, useId, useRef, useState } from "react";
import {
  Button,
  Card,
  CardActions,
  Form,
  FormField,
  ValueMenu,
} from "@lesomnus/nox";
import { useNavigate } from "@tanstack/react-router";
import type { Project } from "#gen/cxz/project_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import type { ConnectionInventory } from "#src/app/workspace-connections.ts";
import { useRemote } from "#src/shared/api/use-remote.ts";
import { useSettings } from "#src/shared/settings/settings.ts";
import {
  defaultModelKey,
  startingModel,
} from "#src/shared/settings/session-settings.ts";
import {
  modelDefault,
  readModelDefaults,
} from "#src/features/settings/installation.ts";
import { SessionModelField } from "./session-model-field";
import {
  accountOption,
  listAccounts,
} from "#src/features/accounts/account-data.ts";
import { AnchoredDialog } from "#src/shared/components/anchored-dialog.tsx";
import { AgentBrand } from "#src/shared/components/agent-brand.tsx";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import { ConnectionIcon } from "#src/shared/components/connection-icon.tsx";
import { useRouteConnections } from "#src/app/router.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import styles from "#src/shared/components/resource-surface.module.css";

export function SessionCreate({
  c: initialConnection,
  projects,
  catalogs,
  initialConnectionHandle,
  initialProject,
  fixedProject,
  anchor,
  trigger,
  centered = true,
  close,
}: {
  c: Connection;
  projects: Project[];
  catalogs?: readonly ConnectionInventory[];
  initialConnectionHandle?: string;
  initialProject?: string;
  fixedProject?: string;
  anchor?: HTMLElement | null;
  trigger?: HTMLElement | null;
  centered?: boolean;
  close: () => void;
}) {
  const initialHandle = useContext(ConnectionScope);
  const routableConnections = useRouteConnections();
  const { sessionLocation } = useResourceRoutes();
  const dialogClose = useDialogClose(close);
  const navigate = useNavigate();
  const formId = useId();
  const pending = useRef(false);
  const request = useRef<AbortController | undefined>(undefined);
  useEffect(() => () => request.current?.abort(), []);
  const chooseScope = fixedProject === undefined;
  const scopes =
    chooseScope && catalogs?.length
      ? catalogs.map(({ connection, handle, inventory }) => ({
          connection,
          handle,
          projects:
            connection === initialConnection ? projects : inventory.projects,
        }))
      : [{ connection: initialConnection, handle: initialHandle, projects }];
  const [chosenHandle, setHandle] = useState(
    initialConnectionHandle ?? initialHandle,
  );
  const [chosenProject, setProject] = useState(
    chosenHandle === initialHandle ? (initialProject ?? "") : "",
  );
  const scope =
    scopes.find(({ handle }) => handle === chosenHandle) ?? scopes[0]!;
  const { connection: c, handle } = scope;
  const project =
    fixedProject ??
    projectId(
      scope.projects.find((project) => projectId(project) === chosenProject) ??
        scope.projects[0],
    );
  const accounts = useRemote((signal) => listAccounts(c, signal), [c]);
  const defaults = useRemote((signal) => readModelDefaults(c, signal), [c]);
  const [alias, setAlias] = useState("");
  const [title, setTitle] = useState("");
  const [chosenModel, setModel] = useState<string>();
  const [remember, setRemember] = useState(false);
  const { store: settings, snapshot } = useSettings();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const creation = useRef({ signature: "", id: "" });
  const availableAccounts = accounts.loading ? [] : (accounts.data ?? []);
  const selected = availableAccounts.find((a) => a.alias === alias);
  const installationModel = modelDefault(defaults.data, selected?.agent ?? "");
  const start = startingModel(
    snapshot.document,
    selected?.agent ?? "",
    installationModel,
  );
  const savedModel = start.model;
  const model = chosenModel ?? savedModel;
  // Until the installation answered, what is shown is not what it starts with.
  const starting =
    chosenModel !== undefined || start.from === "browser"
      ? "ready"
      : defaults.loading
        ? "loading"
        : defaults.error
          ? "failed"
          : "ready";
  function chooseAccount(next: string) {
    if (next === alias) return;
    setAlias(next);
    // The choice was one account's; the next starts from its agent's default.
    setModel(undefined);
    setRemember(false);
  }
  async function createSession() {
    if (
      !selected ||
      !project ||
      starting === "loading" ||
      pending.current ||
      !dialogClose.open
    )
      return;
    if (remember && model !== savedModel) {
      try {
        // What the installation starts with anyway is no preference to keep.
        settings.set(
          defaultModelKey(selected.agent),
          model === installationModel ? undefined : model,
        );
      } catch (error) {
        setError(String(error));
        return;
      }
      // The saved default is now this choice; a retry must not depend on it.
      setModel(model);
    }
    pending.current = true;
    const controller = new AbortController();
    request.current = controller;
    const signature = JSON.stringify([handle, project, alias, title, model]);
    if (creation.current.signature !== signature)
      creation.current = { signature, id: crypto.randomUUID() };
    const clientId = creation.current.id;
    setBusy(true);
    setError("");
    try {
      const account = { key: { case: "alias" as const, value: alias } };
      const ref = projectRef(project);
      const options = { signal: controller.signal, timeoutMs: 10000 };
      const binding = await c.bindings.add({ project: ref, account }, options);
      const session = await c.sessions.add(
        {
          project: ref,
          account,
          authBinding: {
            key: { case: "bindingId", value: binding.bindingId },
          },
          name: title,
          model,
          clientId,
        },
        options,
      );
      if (controller.signal.aborted) return;
      c.store.apply("cxz.Session", [{ key: session.id, value: session }]);
      dialogClose.complete(() => {
        c.pendingSessionStarts.add(session.runtimeId);
        close();
        void navigate(sessionLocation(session, undefined, handle));
      });
    } catch (error) {
      if (controller.signal.aborted) return;
      setError(String(error));
    } finally {
      pending.current = false;
      if (!controller.signal.aborted) setBusy(false);
    }
  }
  return (
    <AnchoredDialog
      title={t("Add session")}
      anchor={anchor}
      centered={centered}
      trigger={trigger}
      open={dialogClose.open}
      close={dialogClose.dismiss}
      onClosed={dialogClose.onClosed}
      busy={busy}
    >
      <form
        id={formId}
        onSubmit={(event) => {
          event.preventDefault();
          void createSession();
        }}
      >
        <Card
          title={t("Add session")}
          close={dialogClose.dismiss}
          closeDisabled={busy}
          closeLabel={t("Close")}
          footer={
            <CardActions>
              <Button
                type="submit"
                form={formId}
                loading={busy}
                disabled={
                  busy || !project || !selected || starting === "loading"
                }
              >
                {t("Confirm")}
              </Button>
              <Button
                type="button"
                disabled={busy}
                onClick={dialogClose.dismiss}
              >
                {t("Cancel")}
              </Button>
            </CardActions>
          }
        >
          <div className={styles.list}>
            <Form
              as="fieldset"
              columns={1}
              disabled={busy}
              aria-label={t("Session details")}
            >
              {chooseScope && (
                <>
                  <FormField label={t("Connection")} required>
                    <ValueMenu
                      label={t("Connection")}
                      value={handle}
                      disabled={busy || scopes.length < 2}
                      options={scopes.map(({ connection, handle }) => {
                        const entry = routableConnections.find(
                          (entry) => entry.handle === handle,
                        );
                        return {
                          value: handle,
                          label: entry?.alias ?? handle.replace(/^@/, ""),
                          icon: (
                            <ConnectionIcon
                              c={connection}
                              baseUrl={connection.baseUrl}
                              transport={entry?.entry?.transport}
                            />
                          ),
                        };
                      })}
                      choose={(value) => {
                        if (value === handle) return;
                        setHandle(value);
                        setProject("");
                        chooseAccount("");
                        setError("");
                      }}
                    />
                  </FormField>
                  <FormField label={t("Project")} required>
                    <ValueMenu
                      label={t("Project")}
                      searchable
                      value={project}
                      display={
                        scope.projects.length
                          ? undefined
                          : t("No projects yet.")
                      }
                      options={scope.projects.map((project) => ({
                        value: projectId(project),
                        label: project.name || project.alias,
                        searchText: project.alias,
                      }))}
                      choose={setProject}
                      disabled={busy || !scope.projects.length}
                    />
                  </FormField>
                </>
              )}
              <FormField label={t("Account")} required>
                <ValueMenu
                  label={t("Account")}
                  reserveDescriptionSpace
                  alignItemWithTrigger
                  value={alias}
                  options={[
                    { value: "", label: t("Choose an account") },
                    ...availableAccounts.map((a) => ({
                      ...accountOption(a),
                      icon: <AgentBrand agent={a.agent} />,
                    })),
                  ]}
                  choose={chooseAccount}
                  disabled={busy || accounts.loading}
                />
              </FormField>
              <SessionModelField
                c={c}
                account={selected}
                saved={savedModel}
                from={start.from}
                starting={starting}
                value={model}
                choose={setModel}
                remember={remember}
                setRemember={setRemember}
                disabled={busy}
              />
              <FormField label={t("Title")} htmlFor={`${formId}-title`}>
                <input
                  id={`${formId}-title`}
                  autoFocus
                  value={title}
                  onChange={(e) => setTitle(e.target.value)}
                  disabled={busy}
                />
              </FormField>
            </Form>
            {(error || (!accounts.loading && accounts.error)) && (
              <ErrorNotice error={error || accounts.error} />
            )}
          </div>
        </Card>
      </form>
    </AnchoredDialog>
  );
}
