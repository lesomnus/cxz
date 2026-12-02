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
import { listAccounts } from "#src/features/accounts/account-data.ts";
import { AnchoredDialog } from "#src/shared/components/anchored-dialog.tsx";
import { AgentBrand } from "#src/shared/components/agent-brand.tsx";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import styles from "#src/shared/components/resource-surface.module.css";

export function SessionCreate({
  c: initialConnection,
  projects,
  catalogs,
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
  initialProject?: string;
  fixedProject?: string;
  anchor?: HTMLElement | null;
  trigger?: HTMLElement | null;
  centered?: boolean;
  close: () => void;
}) {
  const initialHandle = useContext(ConnectionScope);
  const { sessionLocation } = useResourceRoutes();
  const dialogClose = useDialogClose(close);
  const navigate = useNavigate();
  const formId = useId();
  const pending = useRef(false);
  const request = useRef<AbortController | undefined>(undefined);
  useEffect(() => () => request.current?.abort(), []);
  const scopes =
    !fixedProject && catalogs?.length
      ? catalogs.map(({ connection, handle, inventory }) => ({
          connection,
          handle,
          projects:
            connection === initialConnection ? projects : inventory.projects,
        }))
      : [{ connection: initialConnection, handle: initialHandle, projects }];
  const multiple = scopes.length > 1;
  const scoped = !fixedProject && catalogs !== undefined;
  const choices = scopes.flatMap(({ connection, handle, projects }) =>
    projects.map((project) => ({
      connection,
      handle,
      project,
      value: scoped ? `${handle}/${projectId(project)}` : projectId(project),
    })),
  );
  const defaultProject =
    choices.find(
      (choice) =>
        choice.connection === initialConnection &&
        projectId(choice.project) === initialProject,
    ) ??
    choices.find((choice) => choice.connection === initialConnection) ??
    choices[0];
  const [chosenProject, setProject] = useState(
    () => defaultProject?.value ?? "",
  );
  const choice =
    choices.find((choice) => choice.value === chosenProject) ?? defaultProject;
  const c = choice?.connection ?? initialConnection;
  const handle = choice?.handle ?? initialHandle;
  const project = fixedProject ?? projectId(choice?.project);
  const accounts = useRemote((signal) => listAccounts(c, signal), [c]);
  const [alias, setAlias] = useState("");
  const [title, setTitle] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const creation = useRef({ signature: "", id: "" });
  const selected =
    !accounts.loading && accounts.data?.find((a) => a.alias === alias);
  async function createSession() {
    if (!selected || !project || pending.current || !dialogClose.open) return;
    pending.current = true;
    const controller = new AbortController();
    request.current = controller;
    const signature = JSON.stringify([handle, project, alias, title]);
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
          clientId,
        },
        options,
      );
      if (controller.signal.aborted) return;
      c.store.apply("cxz.Session", [{ id: session.id, value: session }]);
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
      title="Add session"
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
          title="Add session"
          close={dialogClose.dismiss}
          closeDisabled={busy}
          closeLabel="Close"
          footer={
            <CardActions>
              <Button
                type="submit"
                form={formId}
                loading={busy}
                disabled={busy || !project || !selected}
              >
                Confirm
              </Button>
              <Button
                type="button"
                disabled={busy}
                onClick={dialogClose.dismiss}
              >
                Cancel
              </Button>
            </CardActions>
          }
        >
          <div className={styles.list}>
            <Form
              as="fieldset"
              columns={1}
              disabled={busy}
              aria-label="Session details"
            >
              {fixedProject === undefined && (
                <FormField label="Project">
                  <ValueMenu
                    label="Project"
                    searchable
                    value={choice?.value ?? ""}
                    options={choices.map(({ project, value }) => ({
                      value,
                      label: project.name || project.alias,
                      searchText: project.alias,
                    }))}
                    groups={
                      multiple
                        ? scopes.map(({ handle }) => ({
                            label: handle,
                            items: choices
                              .filter((choice) => choice.handle === handle)
                              .map(({ project, value }) => ({
                                value,
                                label: project.name || project.alias,
                                searchText: `${project.alias} ${handle}`,
                              })),
                          }))
                        : undefined
                    }
                    choose={(value) => {
                      if (
                        choices.find((choice) => choice.value === value)
                          ?.connection !== c
                      )
                        setAlias("");
                      setProject(value);
                    }}
                    disabled={busy}
                  />
                </FormField>
              )}
              <FormField label="Account">
                <ValueMenu
                  label="Account"
                  reserveDescriptionSpace
                  alignItemWithTrigger
                  value={alias}
                  options={[
                    { value: "", label: "Choose an account" },
                    ...(accounts.data ?? []).map((a) => ({
                      value: a.alias,
                      label: a.name || a.alias,
                      description: a.alias,
                      icon: <AgentBrand agent={a.agent} />,
                    })),
                  ]}
                  choose={setAlias}
                  disabled={busy}
                />
              </FormField>
              <FormField label="Title" htmlFor={`${formId}-title`}>
                <input
                  id={`${formId}-title`}
                  autoFocus
                  value={title}
                  onChange={(e) => setTitle(e.target.value)}
                  disabled={busy}
                />
              </FormField>
            </Form>
            {(error || accounts.error) && (
              <ErrorNotice error={error || accounts.error} />
            )}
          </div>
        </Card>
      </form>
    </AnchoredDialog>
  );
}
