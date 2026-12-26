import { type FormEvent, useEffect, useId, useState } from "react";
import { base64Decode, base64Encode } from "@bufbuild/protobuf/wire";
import {
  Button,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Form,
  FormField,
  Switch,
} from "@lesomnus/nox";
import type { Connection } from "#src/shared/api/connection.ts";
import { changeHost, type HostAccess } from "#src/shared/api/host.ts";
import { ConfirmationDialog } from "#src/shared/components/confirmation-dialog.tsx";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import {
  type FileDraft,
  fileBytes,
  openFile,
} from "#src/shared/editor/file-draft.ts";
import { SourceEditor } from "#src/shared/editor/source-editor.tsx";
import editorStyles from "#src/shared/editor/file-set-editor.module.css";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { HostItem, HostTopic } from "./host-topic";
import styles from "./installation-settings.module.css";

type SharedFile = {
  path: string;
  size: number;
  executable?: boolean;
  revision: string;
  mapped: boolean;
};
type SharedMapping = {
  src: string;
  dst: string;
  agent?: string;
  shared: boolean;
  error?: string;
};
type Shared = {
  files: SharedFile[];
  skipped?: string[];
  truncated?: boolean;
  mappings: SharedMapping[];
  revision: string;
  limit: number;
};
type Saved = { published: boolean; error?: string };

/** A change is made on the host first, and may not have reached the Manager. */
function told(saved: Saved, done: string) {
  if (saved.published) return done;
  return {
    warning: t(
      "Saved on the host, but not given to the Manager. Publish again. {error}",
      { error: saved.error ?? "" },
    ),
  };
}

/** Files on the host that are copied to agents, and where each goes. */
export function HostShare({
  c,
  access,
}: {
  c: Connection;
  access?: HostAccess;
}) {
  const [dialog, setDialog] = useState<
    | { kind: "edit"; file?: SharedFile }
    | { kind: "delete"; file: SharedFile }
    | { kind: "map" }
    | { kind: "unmap"; mapping: SharedMapping }
  >();
  const close = () => setDialog(undefined);
  return (
    <HostTopic<Shared>
      c={c}
      access={access}
      topic="share"
      title={t("Files for agents")}
      commands={[
        [
          "cxz edit share CLAUDE.md",
          t("Edits or creates a file in the shared directory."),
        ],
        [
          "cxz config files add '${CXZ_SHARE_DIR}/CLAUDE.md' '${AGENT_CONFIG_DIR}/CLAUDE.md'",
          t("Copies a file or directory of the host to agents."),
        ],
        [
          "cxz config files remove '${AGENT_CONFIG_DIR}/CLAUDE.md'",
          t("Stops copying. Files that agents already have stay."),
        ],
      ]}
    >
      {(shared, { changes, busy, error, act }) => (
        <>
          <p className={styles.note}>
            {t(
              "Files in the installation's shared directory are copied to agents by the mappings below. An agent gets them when it starts next; the running ones keep what they have.",
            )}
          </p>
          <h3>{t("Shared files")}</h3>
          {shared.files.length ? (
            <ul className={styles.items} aria-label={t("Shared files")}>
              {shared.files.map((file) => (
                <HostItem
                  key={file.path}
                  name={file.path}
                  details={
                    t("{bytes} bytes", { bytes: file.size }) +
                    " · " +
                    (file.mapped
                      ? t("Copied to agents")
                      : t("Not copied by any mapping"))
                  }
                >
                  {changes && (
                    <>
                      <Button
                        disabled={busy}
                        aria-label={t("Edit {name}", { name: file.path })}
                        onClick={() => setDialog({ kind: "edit", file })}
                      >
                        {t("Edit")}
                      </Button>
                      <Button
                        disabled={busy}
                        aria-label={t("Delete {name}", { name: file.path })}
                        onClick={() => setDialog({ kind: "delete", file })}
                      >
                        {t("Delete")}
                      </Button>
                    </>
                  )}
                </HostItem>
              ))}
            </ul>
          ) : (
            <p>{t("No shared files.")}</p>
          )}
          {shared.truncated && (
            <p className={styles.note}>
              {t("There are more files than this list shows.")}
            </p>
          )}
          {!!shared.skipped?.length && (
            <p className={styles.note}>
              {t("Links and special files are not copied: {names}", {
                names: shared.skipped.join(", "),
              })}
            </p>
          )}
          <h3>{t("Mappings")}</h3>
          {shared.mappings.length ? (
            <ul className={styles.items} aria-label={t("Mappings")}>
              {shared.mappings.map((mapping) => (
                <HostItem
                  key={`${mapping.agent ?? ""}\0${mapping.dst}`}
                  name={mapping.dst}
                  details={
                    <>
                      {t("From {source}", { source: mapping.src })}
                      {" · "}
                      {mapping.agent || t("Every agent")}
                      {!mapping.shared && (
                        <>
                          {" · "}
                          {t("Outside the shared directory")}
                        </>
                      )}
                      {mapping.error && (
                        <ErrorNotice error={mapping.error} local />
                      )}
                    </>
                  }
                >
                  {changes && (
                    <Button
                      disabled={busy}
                      aria-label={t("Remove {name}", { name: mapping.dst })}
                      onClick={() => setDialog({ kind: "unmap", mapping })}
                    >
                      {t("Remove")}
                    </Button>
                  )}
                </HostItem>
              ))}
            </ul>
          ) : (
            <p>{t("No mappings.")}</p>
          )}
          {changes && (
            <div className={styles.actions}>
              <Button
                disabled={busy}
                onClick={() => setDialog({ kind: "edit" })}
              >
                {t("New file")}
              </Button>
              <Button
                disabled={busy}
                onClick={() => setDialog({ kind: "map" })}
              >
                {t("Add mapping")}
              </Button>
              <Button
                disabled={busy || !shared.mappings.length}
                onClick={() =>
                  void act(async () =>
                    told(
                      await changeHost<Saved>(c, "share/sync", {}, "POST"),
                      t("Published the files as they are on the host now."),
                    ),
                  )
                }
              >
                {t("Publish again")}
              </Button>
            </div>
          )}
          <p className={styles.note}>
            {t(
              "Mapping a file from elsewhere on the host is done there with `cxz config files add`: from here it would hand any file of the host to an agent.",
            )}
          </p>
          {dialog?.kind === "edit" && (
            <FileDialog
              c={c}
              file={dialog.file}
              taken={shared.files.map((file) => file.path)}
              save={(body, name) =>
                act(async () =>
                  told(
                    await changeHost<Saved>(c, "share/file", body),
                    t("Saved {name}.", { name }),
                  ),
                )
              }
              failure={error}
              close={close}
            />
          )}
          {dialog?.kind === "map" && (
            <MappingDialog
              add={(body) =>
                act(async () =>
                  told(
                    await changeHost<Saved>(c, "share/mapping", {
                      ...body,
                      revision: shared.revision,
                    }),
                    t("Mapping added."),
                  ),
                )
              }
              failure={error}
              close={close}
            />
          )}
          {dialog?.kind === "delete" && (
            <ConfirmationDialog
              title={t("Delete {name}", { name: dialog.file.path })}
              confirmLabel={t("Delete")}
              execute={() =>
                act(async () => {
                  const { path, revision } = dialog.file;
                  return told(
                    await changeHost<Saved>(
                      c,
                      "share/file",
                      { path, revision },
                      "DELETE",
                    ),
                    t("Deleted {name}.", { name: path }),
                  );
                })
              }
              failureMessage={error || undefined}
              close={close}
            >
              <p>
                {t(
                  "The file is deleted from the host. Copies that agents already have stay.",
                )}
              </p>
            </ConfirmationDialog>
          )}
          {dialog?.kind === "unmap" && (
            <ConfirmationDialog
              title={t("Remove the mapping")}
              confirmLabel={t("Remove")}
              execute={() =>
                act(async () => {
                  const { dst, agent = "" } = dialog.mapping;
                  return told(
                    await changeHost<Saved>(
                      c,
                      "share/mapping",
                      { dst, agent, revision: shared.revision },
                      "DELETE",
                    ),
                    t("Mapping removed."),
                  );
                })
              }
              failureMessage={error || undefined}
              close={close}
            >
              <p>
                <code>{dialog.mapping.dst}</code>
              </p>
              <p>{t("Stops copying. Files that agents already have stay.")}</p>
            </ConfirmationDialog>
          )}
        </>
      )}
    </HostTopic>
  );
}

function FileDialog({
  c,
  file,
  taken,
  save,
  failure,
  close,
}: {
  c: Connection;
  file?: SharedFile;
  taken: string[];
  save: (body: object, name: string) => Promise<boolean>;
  /** Why the save failed. */
  failure: string;
  close: () => void;
}) {
  const id = useId();
  const dialog = useDialogClose(close);
  const [path, setPath] = useState(file?.path ?? "");
  const [draft, setDraft] = useState<FileDraft | undefined>(() =>
    file ? undefined : openFile(new Uint8Array()),
  );
  const [error, setError] = useState("");
  const [failed, setFailed] = useState(false);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (!file) return;
    let left = false;
    changeHost<{ data: string | null; executable: boolean }>(
      c,
      "share/open",
      { path: file.path, revision: file.revision },
      "POST",
    ).then(
      ({ data, executable }) => {
        if (!left) setDraft(openFile(base64Decode(data ?? ""), executable));
      },
      (error: Error) => {
        if (!left) setError(error.message);
      },
    );
    return () => {
      left = true;
    };
  }, [c, file]);
  async function submit() {
    if (!draft) return;
    const name = path.trim();
    if (!name || (!file && taken.includes(name))) {
      setError(t("Enter a new relative file path."));
      return;
    }
    setBusy(true);
    setError("");
    setFailed(false);
    const done = await save(
      {
        path: name,
        revision: file?.revision ?? "",
        data: base64Encode(fileBytes(draft)),
        executable: draft.executable,
      },
      name,
    );
    setBusy(false);
    if (done) dialog.dismiss();
    else setFailed(true);
  }
  return (
    <Dialog
      className={editorStyles.dialog}
      open={dialog.open}
      onClose={dialog.dismiss}
      onClosed={dialog.onClosed}
      dismissible={!busy && !draft?.edited}
      aria-busy={busy || (!draft && !error)}
    >
      <DialogHeader>
        <DialogTitle>{file ? file.path : t("New shared file")}</DialogTitle>
      </DialogHeader>
      <DialogBody className={editorStyles.body}>
        {!file && (
          <Form
            as="fieldset"
            columns={1}
            aria-label={t("New shared file")}
            disabled={busy}
          >
            <FormField
              label={t("Path in the shared directory")}
              htmlFor={`${id}-path`}
            >
              <input
                id={`${id}-path`}
                value={path}
                maxLength={1024}
                placeholder="CLAUDE.md"
                autoComplete="off"
                autoFocus
                onChange={(event) => setPath(event.target.value)}
              />
            </FormField>
          </Form>
        )}
        {(error || failed) && <ErrorNotice error={error || failure} local />}
        {!draft && !error && <div role="status">{t("Loading…")}</div>}
        {draft && (
          <>
            <div className={editorStyles.actions}>
              <Switch
                label={t("Executable")}
                checked={draft.executable}
                disabled={busy}
                onChange={(executable) => setDraft({ ...draft, executable })}
              />
              <span>{t("Executable")}</span>
            </div>
            <div className={editorStyles.editor} inert={busy}>
              {draft.text === undefined ? (
                <p>{t("This is not a text file. It is saved as it is.")}</p>
              ) : (
                <SourceEditor
                  path={path || "new"}
                  ariaLabel={t("Contents")}
                  value={draft.text}
                  onChange={(text) =>
                    setDraft({ ...draft, text, edited: true })
                  }
                />
              )}
            </div>
          </>
        )}
        <small>
          {t(
            "Files that agents get are read by them and by whoever uses their projects. Keep passwords and keys out.",
          )}
        </small>
      </DialogBody>
      <DialogFooter>
        <Button
          loading={busy}
          disabled={busy || !draft}
          onClick={() => void submit()}
        >
          {t("Save")}
        </Button>
        <Button disabled={busy} onClick={dialog.dismiss}>
          {t("Cancel")}
        </Button>
      </DialogFooter>
    </Dialog>
  );
}

function MappingDialog({
  add,
  failure,
  close,
}: {
  add: (body: object) => Promise<boolean>;
  failure: string;
  close: () => void;
}) {
  const id = useId();
  const dialog = useDialogClose(close);
  const [src, setSrc] = useState("");
  const [dst, setDst] = useState("${AGENT_CONFIG_DIR}/");
  const [agent, setAgent] = useState("");
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    setFailed(false);
    const done = await add({ src: src.trim(), dst: dst.trim(), agent });
    setBusy(false);
    if (done) dialog.dismiss();
    else setFailed(true);
  }
  return (
    <Dialog
      open={dialog.open}
      onClose={dialog.dismiss}
      onClosed={dialog.onClosed}
      dismissible={!busy}
      aria-busy={busy}
    >
      <form onSubmit={(event) => void submit(event)} noValidate>
        <DialogHeader>
          <DialogTitle>{t("Add mapping")}</DialogTitle>
        </DialogHeader>
        <DialogBody className={styles.dialog}>
          <Form
            as="fieldset"
            columns={1}
            aria-label={t("Add mapping")}
            disabled={busy}
          >
            <FormField
              label={t("File or directory in the shared directory")}
              htmlFor={`${id}-src`}
            >
              <input
                id={`${id}-src`}
                value={src}
                autoComplete="off"
                autoFocus
                placeholder={t("Empty is all of it")}
                onChange={(event) => setSrc(event.target.value)}
              />
            </FormField>
            <FormField
              label={t("Destination in the container")}
              htmlFor={`${id}-dst`}
            >
              <input
                id={`${id}-dst`}
                value={dst}
                autoComplete="off"
                onChange={(event) => setDst(event.target.value)}
              />
            </FormField>
            <FormField label={t("Agent")} htmlFor={`${id}-agent`}>
              <select
                id={`${id}-agent`}
                value={agent}
                onChange={(event) => setAgent(event.target.value)}
              >
                <option value="">{t("Every agent")}</option>
                <option value="claude">claude</option>
                <option value="codex">codex</option>
              </select>
            </FormField>
          </Form>
          <p className={styles.note}>
            {t(
              "A destination starts with ${AGENT_CONFIG_DIR}/, ${SESSION_HOME}/ or ${WORKSPACE}/, or is an absolute path in the container. One that is mapped already for the same agent is replaced.",
            )}
          </p>
          {failed && <ErrorNotice error={failure} local />}
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={busy} disabled={busy}>
            {t("Add")}
          </Button>
          <Button type="button" disabled={busy} onClick={dialog.dismiss}>
            {t("Cancel")}
          </Button>
        </DialogFooter>
      </form>
    </Dialog>
  );
}
