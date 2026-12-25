import { useEffect, useRef, useState } from "react";
import { base64Decode, base64Encode } from "@bufbuild/protobuf/wire";
import {
  ActionMenu,
  Button,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@lesomnus/nox";
import type { Connection } from "#src/shared/api/connection.ts";
import { hostAccess } from "#src/shared/api/host.ts";
import { gatewayFetch } from "#src/shared/api/refusals.ts";
import { fileBytes, openFile } from "#src/shared/editor/file-draft.ts";
import {
  type FileSet,
  FileSetEditor,
} from "#src/shared/editor/file-set-editor.tsx";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { Icon } from "#src/shared/icons/icon.tsx";
import styles from "#src/shared/editor/file-set-editor.module.css";
import tableStyles from "#src/shared/components/resource-table.module.css";
import { DevcontainerEditor, editsDevcontainer } from "./host-devcontainer";

type Kind = "compose" | "template";
type WireFile = { data: string | null; executable?: boolean };
type Source = {
  revision: string;
  files: Record<string, WireFile>;
  builtin?: boolean;
};
type ApplyResult = { revision: string; published: boolean; error?: string };

const title = (kind: Kind) =>
  kind === "compose"
    ? t("Compose override")
    : t("Default devcontainer template");

async function request<T>(
  c: Connection,
  kind: Kind,
  init?: RequestInit,
): Promise<T> {
  const response = await gatewayFetch(
    `${c.baseUrl.replace(/\/$/, "")}/configuration/${kind}`,
    { cache: "no-store", ...init },
  );
  if (!response.ok) throw new Error((await response.text()).trim());
  if (!response.headers.get("Content-Type")?.includes("application/json"))
    throw new Error(
      t("This gateway does not support installation file editing."),
    );
  return response.json();
}

const unpack = (files: Source["files"]): FileSet =>
  new Map(
    Object.entries(files)
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([name, { data, executable }]) => [
        name,
        openFile(base64Decode(data ?? ""), executable),
      ]),
  );
const pack = (files: FileSet): Source["files"] =>
  Object.fromEntries(
    [...files].map(([name, file]) => [
      name,
      { data: base64Encode(fileBytes(file)), executable: file.executable },
    ]),
  );

export function InstallationFileMenu({
  c,
  name,
  active,
}: {
  c: Connection;
  name: string;
  active: boolean;
}) {
  const [kind, setKind] = useState<Kind>();
  const [editing, setEditing] = useState<Kind>();
  // Without a host that takes changes the files are only shown.
  const open = (kind: Kind) =>
    hostAccess(c).then(
      (access) => (editsDevcontainer(access) ? setEditing : setKind)(kind),
      () => setKind(kind),
    );
  return (
    <>
      {editing && (
        <DevcontainerEditor
          c={c}
          kind={editing}
          close={() => setEditing(undefined)}
        />
      )}
      <ActionMenu
        label={t("Controls for {name}", { name })}
        triggerClassName={tableStyles.rowActionTrigger}
        motion={{ from: "top-right", effect: "reveal" }}
        disabled={!active || c.inProcess}
        disabledReason={t(
          "Installation file editing requires a host connection.",
        )}
        groups={[
          {
            label: t("Installation files"),
            items: (["compose", "template"] as const).map((kind) => ({
              label: title(kind),
              icon: (
                <Icon
                  name={kind === "compose" ? "document" : "folder"}
                  aria-hidden="true"
                />
              ),
              run: () => void open(kind),
            })),
          },
        ]}
      />
      {kind && (
        <InstallationEditor
          c={c}
          kind={kind}
          close={() => setKind(undefined)}
        />
      )}
    </>
  );
}

function InstallationEditor({
  c,
  kind,
  close,
}: {
  c: Connection;
  kind: Kind;
  close: () => void;
}) {
  const [open, setOpen] = useState(true);
  const [source, setSource] = useState<Source>();
  const [files, setFiles] = useState<FileSet>(() => new Map());
  const [selected, select] = useState("");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [unpublished, setUnpublished] = useState(false);
  const [restoreBuiltin, setRestoreBuiltin] = useState(false);
  const [reload, setReload] = useState(0);
  const requestRef = useRef<AbortController | null>(null);
  const closeRef = useRef<HTMLButtonElement>(null);
  const isTemplate = kind === "template";
  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError("");
    request<Source>(c, kind, { signal: controller.signal })
      .then((current) => {
        if (controller.signal.aborted) return;
        const draft = unpack(current.files);
        setSource(current);
        setFiles(draft);
        select(
          draft.has("devcontainer.json")
            ? "devcontainer.json"
            : (draft.keys().next().value ?? ""),
        );
      })
      .catch((error: unknown) => {
        if (!controller.signal.aborted) setError(String(error));
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [c, kind, reload]);
  useEffect(() => () => requestRef.current?.abort(), []);

  async function apply() {
    if (!source || requestRef.current) return;
    const next = restoreBuiltin ? new Map() : files;
    const controller = new AbortController();
    requestRef.current = controller;
    setBusy(true);
    setError("");
    try {
      const result = await request<ApplyResult>(c, kind, {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          revision: source.revision,
          files: pack(next),
        }),
        signal: controller.signal,
      });
      if (controller.signal.aborted) return;
      if (result.published) {
        setOpen(false);
      } else {
        setSource({ ...source, revision: result.revision });
        setFiles(next);
        if (!next.has(selected)) select("");
        setUnpublished(true);
        setError(
          t("Files saved on the host. Manager publication failed.") +
            " " +
            (result.error ?? ""),
        );
      }
    } catch (error) {
      if (!controller.signal.aborted) setError(String(error));
    } finally {
      requestRef.current = null;
      if (!controller.signal.aborted) setBusy(false);
    }
  }
  return (
    <Dialog
      className={styles.dialog}
      open={open}
      onClose={() => setOpen(false)}
      onClosed={close}
      dismissible={!busy}
      initialFocus={closeRef}
    >
      <DialogHeader>
        <DialogTitle>{title(kind)}</DialogTitle>
      </DialogHeader>
      <DialogBody className={styles.body} aria-busy={loading || busy}>
        <small>{c.baseUrl}</small>
        {source?.builtin && (
          <small>{t("Editing a copy of the built-in template.")}</small>
        )}
        {loading && <div role="status">{t("Loading…")}</div>}
        {error && <ErrorNotice error={error} />}
        {!loading && !source && (
          <Button onClick={() => setReload((n) => n + 1)}>{t("Retry")}</Button>
        )}
        {restoreBuiltin && (
          <p>
            {t(
              "The built-in template will be restored when you apply changes.",
            )}
          </p>
        )}
        {source && !restoreBuiltin && (
          <FileSetEditor
            files={files}
            change={setFiles}
            selected={selected}
            select={select}
            required={isTemplate ? "devcontainer.json" : undefined}
            single={!isTemplate}
            busy={busy}
          />
        )}
        {source && (
          <small>
            {t(
              "Changes take effect when project containers are created or recreated.",
            )}
          </small>
        )}
      </DialogBody>
      <DialogFooter>
        {isTemplate && source && !source.builtin && !unpublished && (
          <Button
            disabled={busy}
            onClick={() => setRestoreBuiltin(!restoreBuiltin)}
          >
            {restoreBuiltin ? t("Cancel") : t("Restore built-in template")}
          </Button>
        )}
        <Button
          disabled={
            busy || !source || (!files.size && !restoreBuiltin && !unpublished)
          }
          loading={busy}
          onClick={() => void apply()}
        >
          {unpublished ? t("Retry") : t("Apply changes")}
        </Button>
        <Button ref={closeRef} disabled={busy} onClick={() => setOpen(false)}>
          {t("Close")}
        </Button>
      </DialogFooter>
    </Dialog>
  );
}
