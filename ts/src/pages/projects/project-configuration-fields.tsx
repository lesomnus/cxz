import { ConnectError } from "@connectrpc/connect";
import { useEffect, useId, useRef, useState, type FormEvent } from "react";
import {
  Button,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Form,
  FormField,
  ValueMenu,
} from "@lesomnus/nox";
import { ContainerState, type Project } from "#gen/cxz/project_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import { useProjectBackend } from "#src/shared/api/project-backend.ts";
import { projectId } from "#src/shared/api/project-id.ts";
import { useRemote } from "#src/shared/api/use-remote.ts";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import { SourceEditor } from "#src/shared/editor/source-editor.tsx";
import { errorNotificationOptions } from "#src/shared/errors/error-notification.ts";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { trustRequired } from "./config-trust";
import {
  configurationFiles,
  defaultTemplate,
  resolvedCompose,
  validateConfiguration,
} from "./project-configuration";
import { removeContainer, startContainer } from "./project-container";
import styles from "./project-configuration.module.css";
import actionStyles from "./project-actions.module.css";

// What the manager refuses, such as a file outside the workspace, it says in
// words meant for the person who chose it.
const message = (error: unknown) => ConnectError.from(error).rawMessage;

/** The configuration a project uses, and the two things a person does about it. */
export function ProjectConfiguration({
  c,
  project,
  updated,
  refresh,
}: {
  c: Connection;
  project: Project;
  updated: (project: Project) => void;
  /** Reads the project again, after a change that got only part of the way. */
  refresh: () => Promise<void>;
}) {
  const [open, setOpen] = useState<"effective" | "change">();
  const backend = useProjectBackend(c);
  const kind = backend.status === "ready" ? backend.kind : undefined;
  if (kind === "kubernetes")
    return (
      <span className={styles.note}>
        {t(
          "Set when a Kubernetes project is added. It cannot be changed or shown here.",
        )}
      </span>
    );
  return (
    <div className={styles.field}>
      {project.config ? (
        <code className={styles.path}>{project.config}</code>
      ) : (
        <span className={styles.note}>{t("Found automatically")}</span>
      )}
      {kind !== undefined && (
        <span className={styles.actions}>
          <Button type="button" onClick={() => setOpen("effective")}>
            {t("Effective configuration")}
          </Button>
          <Button type="button" onClick={() => setOpen("change")}>
            {t("Change configuration")}
          </Button>
        </span>
      )}
      {open === "effective" && (
        <EffectiveConfiguration
          c={c}
          project={project}
          close={() => setOpen(undefined)}
        />
      )}
      {open === "change" && (
        <ChangeConfiguration
          c={c}
          project={project}
          updated={updated}
          refresh={refresh}
          close={() => setOpen(undefined)}
        />
      )}
    </div>
  );
}

function EffectiveConfiguration({
  c,
  project,
  close,
}: {
  c: Connection;
  project: Project;
  close: () => void;
}) {
  const dialog = useDialogClose(close);
  const closeButton = useRef<HTMLButtonElement>(null);
  const [chosen, setChosen] = useState("");
  const { data, loading, error, reload } = useRemote(
    (signal) =>
      c.installation.renderDevcontainer(
        { handle: projectId(project) },
        { signal, timeoutMs: 30_000, ...errorNotificationOptions(false) },
      ),
    [c, projectId(project)],
  );
  const files = data?.files ?? [];
  const file =
    files.find((entry) => entry.name === chosen) ??
    files.find((entry) => entry.name === resolvedCompose) ??
    files[0];
  const template = data && defaultTemplate(data);
  return (
    <Dialog
      className={styles.dialog}
      open={dialog.open}
      onClose={dialog.dismiss}
      onClosed={dialog.onClosed}
      initialFocus={closeButton}
    >
      <DialogHeader>
        <DialogTitle>{t("Effective configuration")}</DialogTitle>
      </DialogHeader>
      <DialogBody className={styles.body} aria-busy={loading}>
        <p>
          {t(
            "What cxz wrote when it last built this project's container. Edits made since then to the project's files, the Compose override or the default template take effect when the container is recreated.",
          )}
        </p>
        {loading && <div role="status">{t("Loading…")}</div>}
        {error && (
          <>
            <ErrorNotice error={message(error)} local />
            <p className={styles.note}>
              {t(
                "There is nothing to show until the project has been started once.",
              )}
            </p>
            <Button type="button" onClick={() => void reload()}>
              {t("Retry")}
            </Button>
          </>
        )}
        {template === "applied" && (
          <p>
            {t(
              "This container was built from the installation's default template.",
            )}
          </p>
        )}
        {template === "unknown" && (
          <p>
            {t(
              "No single configuration file of the project's own was found. The installation's default template is used, unless the project has several files and none was chosen.",
            )}
          </p>
        )}
        {data?.note && <p>{data.note}</p>}
        {file && (
          <>
            <ValueMenu
              label={t("Files")}
              value={file.name}
              options={files.map(({ name }) => ({ value: name, label: name }))}
              choose={setChosen}
            />
            <small className={styles.note}>{file.role}</small>
            <small className={styles.path}>{file.source}</small>
            <div className={styles.editor}>
              <SourceEditor
                key={file.name}
                path={file.name}
                ariaLabel={file.name}
                value={new TextDecoder().decode(file.data)}
                readOnly
              />
            </div>
          </>
        )}
      </DialogBody>
      <DialogFooter>
        <Button ref={closeButton} type="button" onClick={dialog.dismiss}>
          {t("Close")}
        </Button>
      </DialogFooter>
    </Dialog>
  );
}

function ChangeConfiguration({
  c,
  project,
  updated,
  refresh,
  close,
}: {
  c: Connection;
  project: Project;
  updated: (project: Project) => void;
  refresh: () => Promise<void>;
  close: () => void;
}) {
  const dialog = useDialogClose(close);
  const id = useId();
  const cancel = useRef<HTMLButtonElement>(null);
  const alive = useRef(true);
  const pending = useRef(false);
  const [value, setValue] = useState(project.config);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  // The findings a start came back with, which are what is being agreed to.
  const [findings, setFindings] = useState<string[]>();
  const [removed, setRemoved] = useState(
    project.status?.containerState === ContainerState.ABSENT,
  );
  const [hadContainer] = useState(!removed);
  const [running] = useState(
    project.status?.containerState === ContainerState.RUNNING,
  );
  const candidates = useRemote(
    (signal) => configurationFiles(c, project, signal),
    [c],
    { enabled: running },
  );
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  const config = value.trim();
  const invalid = validateConfiguration(config);
  // Applying the same path again is Remove and Start, which are on the page.
  const unchanged = config === project.config && !removed;

  async function apply(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (pending.current || invalid || unchanged) return;
    pending.current = true;
    setBusy(true);
    setError("");
    try {
      if (!removed) {
        updated(await removeContainer(c, project));
        if (alive.current) setRemoved(true);
      }
      const started = await startContainer(c, project, !!findings, config);
      updated(started);
      if (alive.current) dialog.dismiss();
    } catch (failure) {
      const asked = trustRequired(failure);
      if (alive.current) {
        if (asked) {
          // A yes is to what was read then. The manager reads the files again
          // before it starts, and asks again when they ask for something else.
          if (findings)
            setError(
              t(
                "The configuration changed after you were asked. This is what it asks for now.",
              ),
            );
          setFindings(asked);
        } else setError(message(failure));
      }
      // How far it got is the manager's to say.
      await refresh().catch(() => {});
    } finally {
      pending.current = false;
      if (alive.current) setBusy(false);
    }
  }

  return (
    <Dialog
      open={dialog.open}
      onClose={dialog.dismiss}
      onClosed={dialog.onClosed}
      dismissible={!busy}
      initialFocus={cancel}
      aria-busy={busy}
      className="confirmation-dialog"
    >
      <form onSubmit={apply}>
        <DialogHeader>
          <DialogTitle>
            {findings ? t("Trust configuration") : t("Change configuration")}
          </DialogTitle>
        </DialogHeader>
        <DialogBody>
          {findings ? (
            <div>
              <p>
                <code className={styles.path}>{config}</code>
              </p>
              <p>
                {t(
                  "This project's devcontainer configuration asks for access beyond its container. Start it only if you trust this configuration.",
                )}
              </p>
              <ul className={actionStyles.findings}>
                {findings.map((finding) => (
                  <li key={finding}>
                    <code>{finding}</code>
                  </li>
                ))}
              </ul>
              <p className="muted">
                {t("You will be asked again if the configuration changes.")}
              </p>
            </div>
          ) : (
            <Form
              as="fieldset"
              columns={1}
              disabled={busy}
              aria-label={t("Change configuration")}
            >
              {!!candidates.data?.length && (
                <FormField label={t("Files in the workspace")}>
                  <ValueMenu
                    label={t("Files in the workspace")}
                    value={candidates.data.includes(config) ? config : ""}
                    options={[
                      ...(candidates.data.includes(config)
                        ? []
                        : [
                            {
                              value: "",
                              label: t("Choose a file"),
                              muted: true,
                            },
                          ]),
                      ...candidates.data.map((path) => ({
                        value: path,
                        label: path,
                      })),
                    ]}
                    disabled={busy}
                    choose={(path) => path && setValue(path)}
                  />
                </FormField>
              )}
              <FormField
                label={t("Devcontainer configuration")}
                htmlFor={`${id}-config`}
              >
                <input
                  id={`${id}-config`}
                  autoComplete="off"
                  spellCheck={false}
                  placeholder=".devcontainer/devcontainer.json"
                  value={value}
                  onChange={(event) => setValue(event.target.value)}
                />
              </FormField>
              <small className={styles.note} role="status">
                {candidates.loading
                  ? t("Looking for devcontainer files…")
                  : !running
                    ? t(
                        "Files can be listed only while the project is running. Enter a path relative to the workspace.",
                      )
                    : candidates.error
                      ? t(
                          "The workspace could not be listed. Enter a path relative to the workspace.",
                        )
                      : t("The path is relative to the workspace.")}
              </small>
            </Form>
          )}
          {hadContainer && !removed && (
            <div>
              <p>
                {t(
                  "The container is removed and a new one is built from this file, which can take minutes. The project is started and all its sessions are stopped. Keep this page open until it finishes.",
                )}
              </p>
              <p>
                {t(
                  "Lost: running work, and everything written only inside the container, such as packages installed by hand. Kept: the workspace, sessions, conversation history and volumes.",
                )}
              </p>
            </div>
          )}
          {hadContainer && removed && (
            <p>
              {t(
                "The previous container has been removed. If you stop here, the project stays stopped until you start it.",
              )}
            </p>
          )}
          {!hadContainer && !findings && (
            <p>
              {t(
                "This project has no container. One is built from this file, which can take minutes, and the project is started. Keep this page open until it finishes.",
              )}
            </p>
          )}
          {error && <ErrorNotice error={error} local />}
        </DialogBody>
        <DialogFooter>
          <Button
            type="submit"
            loading={busy}
            disabled={busy || !!invalid || unchanged}
          >
            {findings
              ? t("Trust and start")
              : removed
                ? t("Start with this file")
                : t("Recreate container")}
          </Button>
          <Button
            ref={cancel}
            type="button"
            disabled={busy}
            onClick={dialog.dismiss}
          >
            {t("Cancel")}
          </Button>
        </DialogFooter>
      </form>
    </Dialog>
  );
}
