import { useEffect, useRef, useState } from "react";
import { base64Decode, base64Encode } from "@bufbuild/protobuf/wire";
import {
  Button,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@lesomnus/nox";
import type { Connection } from "#src/shared/api/connection.ts";
import {
  changeHost,
  type HostAccess,
  HostError,
  readHost,
} from "#src/shared/api/host.ts";
import { ConfirmationDialog } from "#src/shared/components/confirmation-dialog.tsx";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import { ResourceFields } from "#src/shared/components/resource-fields.tsx";
import { fileBytes, openFile } from "#src/shared/editor/file-draft.ts";
import editorStyles from "#src/shared/editor/file-set-editor.module.css";
import {
  type FileSet,
  FileSetEditor,
} from "#src/shared/editor/file-set-editor.tsx";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { HostTopic } from "./host-topic";
import styles from "./installation-settings.module.css";

const topic = "devcontainer";

type Kind = "compose" | "template";
type Files = Record<string, { data: string | null; executable?: boolean }>;
type Source = { revision: string; files: Files; builtin?: boolean };
type Saved = { revision: string; published: boolean; error?: string };
type Standing = {
  compose: boolean;
  /** Why it is edited on the host only. */
  compose_locked?: string;
  template: boolean;
  template_locked?: string;
};

const title = (kind: Kind) =>
  kind === "compose"
    ? t("Compose override")
    : t("Default devcontainer template");

/** Whether the files can be edited over this connection. */
export const editsDevcontainer = (access?: HostAccess) =>
  access?.host === "ready" && access.changes && access.topics.includes(topic);

/** What the installation gives the container of every project. */
export function HostDevcontainer({
  c,
  access,
}: {
  c: Connection;
  access?: HostAccess;
}) {
  const [editing, setEditing] = useState<Kind>();
  const [resetting, setResetting] = useState<{ revision: string }>();
  return (
    <HostTopic<Standing>
      c={c}
      access={access}
      topic={topic}
      title={t("Devcontainer defaults")}
      commands={[
        [
          "cxz edit docker-compose",
          t(
            "Edits the shared Compose override. The template is the devcontainer directory beside settings.jsonc.",
          ),
        ],
      ]}
    >
      {(now, { changes, busy, error, act }) => (
        <>
          <p className={styles.note}>
            {t(
              "What every project's container gets: the Compose override is merged into each, and the template makes those of projects without a devcontainer of their own.",
            )}
          </p>
          <ResourceFields
            rows={[
              [t("Compose override"), now.compose ? t("Set") : t("None")],
              [
                t("Default devcontainer template"),
                now.template ? t("This installation's own") : t("Built-in"),
              ],
            ]}
          />
          {(["compose", "template"] as const).map((kind) => {
            const locked = now[`${kind}_locked`];
            return (
              locked && (
                <p key={kind} className={styles.note}>
                  {t("{name} is edited on the host: {reason}", {
                    name: title(kind),
                    reason: locked,
                  })}
                </p>
              )
            );
          })}
          {changes && (
            <div className={styles.actions}>
              <Button
                disabled={busy || !!now.compose_locked}
                onClick={() => setEditing("compose")}
              >
                {t("Edit Compose override")}
              </Button>
              <Button
                disabled={busy || !!now.template_locked}
                onClick={() => setEditing("template")}
              >
                {t("Edit template")}
              </Button>
              {now.template && !now.template_locked && (
                <Button
                  disabled={busy}
                  onClick={() =>
                    void act(async () => {
                      const { revision } = await readHost<Source>(
                        c,
                        `${topic}/template`,
                      );
                      setResetting({ revision });
                      return "";
                    })
                  }
                >
                  {t("Use the built-in template")}
                </Button>
              )}
            </div>
          )}
          {editing && (
            <DevcontainerEditor
              c={c}
              kind={editing}
              saved={() =>
                act(async () =>
                  t(
                    "Saved. Containers take it when they are created or recreated.",
                  ),
                )
              }
              close={() => setEditing(undefined)}
            />
          )}
          {resetting && (
            <ConfirmationDialog
              title={t("Use the built-in template")}
              confirmLabel={t("Delete and use the built-in")}
              failureMessage={error || undefined}
              execute={() =>
                act(async () => {
                  const saved = await changeHost<Saved>(
                    c,
                    `${topic}/template`,
                    { ...resetting, files: {} },
                  );
                  return saved.published
                    ? t(
                        "Saved. Containers take it when they are created or recreated.",
                      )
                    : { warning: unpublished(saved) };
                })
              }
              close={() => setResetting(undefined)}
            >
              <p>
                {t(
                  "The files of this installation's own template are deleted from the host. Running containers stay as they are.",
                )}
              </p>
            </ConfirmationDialog>
          )}
        </>
      )}
    </HostTopic>
  );
}

const unpublished = ({ error }: Saved) =>
  t("Saved on the host, but not given to the Manager. {error}", {
    error: error ?? "",
  });

const unpack = (files: Files): FileSet =>
  new Map(
    Object.entries(files)
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([name, { data, executable }]) => [
        name,
        openFile(base64Decode(data ?? ""), executable),
      ]),
  );
const pack = (files: FileSet): Files =>
  Object.fromEntries(
    [...files].map(([name, file]) => [
      name,
      { data: base64Encode(fileBytes(file)), executable: file.executable },
    ]),
  );

export function DevcontainerEditor({
  c,
  kind,
  saved,
  close,
}: {
  c: Connection;
  kind: Kind;
  /** After the files are saved and given to the Manager. */
  saved?: () => void;
  close: () => void;
}) {
  const dialog = useDialogClose(close);
  const closeButton = useRef<HTMLButtonElement>(null);
  const [source, setSource] = useState<Source>();
  const [locked, setLocked] = useState<string>();
  const [files, setFiles] = useState<FileSet>(() => new Map());
  const [selected, select] = useState("");
  const [changed, setChanged] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  // Saved, but the Manager does not have it.
  const [retry, setRetry] = useState(false);
  const [findings, setFindings] = useState<string[]>();
  const [reload, setReload] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    setError("");
    Promise.all([
      readHost<Source>(c, `${topic}/${kind}`, signal),
      readHost<Standing>(c, topic, signal),
    ]).then(
      ([source, standing]) => {
        if (signal.aborted) return;
        const files = unpack(source.files);
        setSource(source);
        setLocked(standing[`${kind}_locked`]);
        setFiles(files);
        select(
          files.has("devcontainer.json")
            ? "devcontainer.json"
            : (files.keys().next().value ?? ""),
        );
      },
      (error: Error) => {
        if (!signal.aborted) setError(error.message);
      },
    );
    return () => controller.abort();
  }, [c, kind, reload]);

  function change(next: FileSet) {
    setFiles(next);
    setChanged(true);
    // They are of what was sent.
    setFindings(undefined);
  }
  async function save() {
    if (!source || busy) return;
    setBusy(true);
    setError("");
    try {
      const result = await changeHost<Saved>(c, `${topic}/${kind}`, {
        revision: source.revision,
        files: pack(files),
        agreed: findings,
      });
      setFindings(undefined);
      setChanged(false);
      if (result.published) {
        dialog.dismiss();
        saved?.();
        return;
      }
      setSource({ ...source, revision: result.revision });
      setRetry(true);
      setError(unpublished(result));
    } catch (error) {
      const asked = error instanceof HostError ? error.findings : undefined;
      setFindings(asked);
      if (!asked) setError(error instanceof Error ? error.message : `${error}`);
    } finally {
      setBusy(false);
    }
  }
  return (
    <Dialog
      className={editorStyles.dialog}
      open={dialog.open}
      onClose={dialog.dismiss}
      onClosed={dialog.onClosed}
      dismissible={!busy && !changed}
      initialFocus={closeButton}
    >
      <DialogHeader>
        <DialogTitle>{title(kind)}</DialogTitle>
      </DialogHeader>
      <DialogBody
        className={editorStyles.body}
        aria-busy={busy || (!source && !error)}
      >
        <small>{c.baseUrl}</small>
        {source?.builtin && (
          <small>
            {t(
              "This is a copy of the built-in template. Saving it makes it this installation's own.",
            )}
          </small>
        )}
        {locked && (
          <p>
            {t("{name} is edited on the host: {reason}", {
              name: title(kind),
              reason: locked,
            })}
          </p>
        )}
        {!source &&
          (error ? (
            <Button onClick={() => setReload((n) => n + 1)}>
              {t("Retry")}
            </Button>
          ) : (
            <p role="status">{t("Loading…")}</p>
          ))}
        {source && (
          <>
            <FileSetEditor
              files={files}
              change={change}
              selected={selected}
              select={select}
              required={kind === "template" ? "devcontainer.json" : undefined}
              single={kind === "compose"}
              readOnly={!!locked}
              busy={busy}
            />
            <small>
              {t(
                "Running containers stay as they are. A container takes this when it is created or recreated.",
              )}
            </small>
          </>
        )}
        {findings && (
          <div role="alert" className={styles.dialog}>
            <p>
              {t(
                "This gives the container of every project that uses it access to the host. Each project is still asked before its container starts with it:",
              )}
            </p>
            <ul>
              {findings.map((finding) => (
                <li key={finding}>{finding}</li>
              ))}
            </ul>
          </div>
        )}
        {error && <ErrorNotice error={error} local />}
      </DialogBody>
      <DialogFooter>
        {!locked && (
          <Button
            loading={busy}
            disabled={busy || !source || !files.size}
            onClick={() => void save()}
          >
            {findings ? t("Allow and save") : retry ? t("Retry") : t("Save")}
          </Button>
        )}
        <Button ref={closeButton} disabled={busy} onClick={dialog.dismiss}>
          {changed ? t("Cancel") : t("Close")}
        </Button>
      </DialogFooter>
    </Dialog>
  );
}
