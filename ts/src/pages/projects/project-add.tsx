import {
  useContext,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type FormEvent,
} from "react";
import {
  Button,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Form,
  FormField,
  ScrollArea,
  ValueMenu,
} from "@lesomnus/nox";
import { parseAlias } from "@lesomnus/payday/slug";
import type { Project } from "#gen/cxz/project_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import { useProjectBackend } from "#src/shared/api/project-backend.ts";
import { kubernetesWorkspace } from "#src/shared/api/project-id.ts";
import { ConnectionIcon } from "#src/shared/components/connection-icon.tsx";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { connectionProblemMessage } from "#src/shared/api/connection-state.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import { useRouteConnections } from "#src/app/router.tsx";
import {
  useWorkspaceConnection,
  WorkspaceConnectionAccess,
} from "#src/app/workspace-connections.ts";
import { KubernetesProjectFields } from "./kubernetes-project-fields";
import {
  defaultKubernetesProjectSettings,
  readKubernetesProjectSettings,
} from "./kubernetes-project-settings";
import { validateProjectField } from "./project-edit";
import styles from "./project-add.module.css";

type ProjectDraft = {
  workspace: string;
  name: string;
  alias: string;
  config?: string;
};

const emptyDraft: ProjectDraft = { workspace: "", name: "", alias: "" };

export function ProjectAdd({
  c,
  added,
  close,
}: {
  c: Connection;
  added: (project: Project, connection: string) => void;
  close: () => void;
}) {
  useLocale();
  const dialog = useDialogClose(close);
  const id = useId();
  const request = useRef<AbortController | undefined>(undefined);
  useEffect(() => () => request.current?.abort(), []);
  const [selected, setSelected] = useState<string>();
  const [draft, setDraft] = useState(emptyDraft);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const connections = useRouteConnections();
  const entry =
    connections.find((item) => item.handle === selected) ??
    connections.find((item) => item.baseUrl === c.baseUrl) ??
    connections[0];
  const target = entry && { ...entry, baseUrl: entry.baseUrl || c.baseUrl };
  const connection = useWorkspaceConnection(c, target?.baseUrl);
  const access = useContext(WorkspaceConnectionAccess);
  const runtime = useProjectBackend(connection);
  const backend = runtime.status === "ready" ? runtime.kind : undefined;
  const problem = target && access?.unavailable.get(target.handle);
  const connectionError =
    runtime.status === "error"
      ? runtime.error
      : problem && problem !== "detached"
        ? connectionProblemMessage(problem)
        : "";
  const docker = backend === "docker";
  const kubernetes = backend === "kubernetes";
  const config =
    draft.config ?? (kubernetes ? defaultKubernetesProjectSettings : "");
  const kubeSettings = useMemo(
    () => (kubernetes ? readKubernetesProjectSettings(config) : undefined),
    [config, kubernetes],
  );
  const workspace = kubernetes ? kubernetesWorkspace : draft.workspace.trim();
  const valid = !!connection && (docker ? !!workspace : !!kubeSettings?.value);
  const set = (field: keyof ProjectDraft, value: string) =>
    setDraft((old) => ({ ...old, [field]: value }));

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!valid || !connection || !target || request.current || !dialog.open)
      return;
    setError("");
    const name = draft.name.trim();
    const alias = draft.alias.trim();
    const invalid =
      (name && validateProjectField("name", name)) ||
      (alias && validateProjectField("alias", alias));
    if (invalid) {
      setError(invalid);
      return;
    }
    const controller = new AbortController();
    request.current = controller;
    setBusy(true);
    try {
      const project = await connection.projects.add(
        {
          workspace,
          name,
          alias: alias ? parseAlias(alias) : "",
          // Older managers also accept the JSON representation of these settings.
          config: kubeSettings
            ? JSON.stringify(kubeSettings.value)
            : config.trim(),
        },
        { signal: controller.signal, timeoutMs: 30000 },
      );
      if (controller.signal.aborted) return;
      connection.store.apply("cxz.Project", [
        { id: project.id, value: project },
      ]);
      dialog.complete(() => added(project, target.handle));
    } catch (error) {
      if (!controller.signal.aborted) setError(String(error));
    } finally {
      request.current = undefined;
      if (!controller.signal.aborted) setBusy(false);
    }
  }

  return (
    <Dialog
      className="dialog-outside-scrollbar"
      open={dialog.open}
      onClose={dialog.dismiss}
      onClosed={dialog.onClosed}
      dismissible={!busy}
      aria-busy={busy}
    >
      <form className={styles.form} onSubmit={submit}>
        <DialogHeader>
          <DialogTitle>{t("Add project")}</DialogTitle>
        </DialogHeader>
        <DialogBody className={styles.body}>
          <ScrollArea
            scrollbarOffset={-8}
            scrollbarLabel={t("Project details")}
          >
            <Form
              as="fieldset"
              columns={1}
              disabled={busy}
              aria-label={t("Project details")}
            >
              <FormField label={t("Connection")} className={styles.connection}>
                <ValueMenu
                  label={t("Connection")}
                  menuClassName={styles.connection}
                  value={target?.handle ?? ""}
                  disabled={busy || !connections.length}
                  options={connections.map((item) => ({
                    value: item.handle,
                    label: item.alias,
                    icon: (
                      <ConnectionIcon
                        c={c}
                        transport={item.entry?.transport}
                        baseUrl={item.baseUrl || c.baseUrl}
                      />
                    ),
                  }))}
                  choose={(value) => {
                    if (target?.handle === value) return;
                    setSelected(value);
                    setDraft(emptyDraft);
                    setError("");
                  }}
                />
              </FormField>
              {target && backend === undefined && !connectionError && (
                <small role="status">
                  {problem === "detached"
                    ? `${connectionProblemMessage(problem)} ${t("It reconnects on its own; waiting…")}`
                    : t("Loading…")}
                </small>
              )}
              {connectionError && target && (
                <div className={styles.error}>
                  <ErrorNotice error={connectionError} local />
                  <Button
                    type="button"
                    onClick={() => {
                      if (connection) void connection.projectBackend.load(true);
                      else access?.retry(target.handle);
                    }}
                  >
                    {t("Retry")}
                  </Button>
                </div>
              )}
              {backend !== undefined && !docker && !kubernetes && (
                <ErrorNotice
                  error={t(
                    backend
                      ? "Unsupported project runtime"
                      : "Update the connected manager to report its project runtime.",
                  )}
                />
              )}
              {(docker || kubernetes) && (
                <>
                  {docker && (
                    <FormField
                      label={t("Workspace path")}
                      htmlFor={`${id}-workspace`}
                    >
                      <input
                        id={`${id}-workspace`}
                        required
                        autoComplete="off"
                        value={draft.workspace}
                        placeholder="/workspace/my-project"
                        onChange={(event) =>
                          set("workspace", event.target.value)
                        }
                      />
                    </FormField>
                  )}
                  <Form
                    as="fieldset"
                    columns={2}
                    className={styles.projectNames}
                  >
                    <FormField label={t("Display name")} htmlFor={`${id}-name`}>
                      <input
                        id={`${id}-name`}
                        value={draft.name}
                        onChange={(event) => set("name", event.target.value)}
                      />
                    </FormField>
                    <FormField label={t("Alias")} htmlFor={`${id}-alias`}>
                      <input
                        id={`${id}-alias`}
                        autoComplete="off"
                        value={draft.alias}
                        onChange={(event) => set("alias", event.target.value)}
                      />
                    </FormField>
                  </Form>
                  {docker ? (
                    <FormField
                      label={t("Devcontainer configuration")}
                      htmlFor={`${id}-config`}
                    >
                      <input
                        id={`${id}-config`}
                        placeholder=".devcontainer/devcontainer.json"
                        value={config}
                        onChange={(event) => set("config", event.target.value)}
                      />
                    </FormField>
                  ) : (
                    kubeSettings && (
                      <KubernetesProjectFields
                        source={config}
                        settings={kubeSettings}
                        onChange={(value) => set("config", value)}
                        disabled={busy}
                      />
                    )
                  )}
                </>
              )}
              {error && <ErrorNotice error={error} local />}
            </Form>
          </ScrollArea>
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={busy} disabled={busy || !valid}>
            {t("Confirm")}
          </Button>
          <Button type="button" onClick={dialog.dismiss} disabled={busy}>
            {t("Cancel")}
          </Button>
        </DialogFooter>
      </form>
    </Dialog>
  );
}
