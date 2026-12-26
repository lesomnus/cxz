import { useEffect, useRef, useState } from "react";
import { base64Decode } from "@bufbuild/protobuf/wire";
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
import { openFile } from "#src/shared/editor/file-draft.ts";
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
    throw new Error(t("This gateway does not show installation files."));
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
          "Installation files are shown for the selected host connection only.",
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
        <InstallationFiles c={c} kind={kind} close={() => setKind(undefined)} />
      )}
    </>
  );
}

function InstallationFiles({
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
  const [reload, setReload] = useState(0);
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

  return (
    <Dialog
      className={styles.dialog}
      open={open}
      onClose={() => setOpen(false)}
      onClosed={close}
      initialFocus={closeRef}
    >
      <DialogHeader>
        <DialogTitle>{title(kind)}</DialogTitle>
      </DialogHeader>
      <DialogBody className={styles.body} aria-busy={loading}>
        <small>{c.baseUrl}</small>
        {source?.builtin && (
          <small>{t("This is the built-in template.")}</small>
        )}
        {loading && <div role="status">{t("Loading…")}</div>}
        {error && <ErrorNotice error={error} />}
        {!loading && !source && (
          <Button onClick={() => setReload((n) => n + 1)}>{t("Retry")}</Button>
        )}
        {source && (
          <>
            <p>
              {isTemplate
                ? t(
                    "To change the template, edit the devcontainer directory beside settings.jsonc on the installation's host. The next `cxz up` there applies it.",
                  )
                : t(
                    "To change this file, run `cxz edit docker-compose` on the installation's host.",
                  )}
            </p>
            <FileSetEditor
              files={files}
              change={setFiles}
              selected={selected}
              select={select}
              single={!isTemplate}
              readOnly
            />
            <small>
              {t(
                "Changes take effect when project containers are created or recreated.",
              )}
            </small>
          </>
        )}
      </DialogBody>
      <DialogFooter>
        <Button ref={closeRef} onClick={() => setOpen(false)}>
          {t("Close")}
        </Button>
      </DialogFooter>
    </Dialog>
  );
}
