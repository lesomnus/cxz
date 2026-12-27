import { useEffect, useRef, useState } from "react";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  Button,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@lesomnus/nox";
import type { Skill } from "#gen/cxz/skill_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import { skillContents } from "#src/shared/api/skill-upload.ts";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import { fileBytes, openFile } from "#src/shared/editor/file-draft.ts";
import {
  type FileSet,
  FileSetEditor,
} from "#src/shared/editor/file-set-editor.tsx";
import styles from "#src/shared/editor/file-set-editor.module.css";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import { skillRef } from "./skill-data";

/** The contents of a skill, which are saved as they are read: whole. */
export function SkillFilesDialog({
  c,
  name,
  readOnly,
  saved,
  close,
}: {
  c: Connection;
  name: string;
  readOnly: boolean;
  saved: (skill: Skill) => void;
  close: () => void;
}) {
  useLocale();
  const dialog = useDialogClose(close);
  const closeButton = useRef<HTMLButtonElement>(null);
  const [skill, setSkill] = useState<Skill>();
  const [files, setFiles] = useState<FileSet>(() => new Map());
  const [selected, select] = useState("");
  const [dirty, setDirty] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    setError("");
    void (async () => {
      try {
        // The version is read first: contents that change in between are then
        // refused when they are saved, rather than overwritten.
        const skill = await c.skills.get({ ref: skillRef(name) }, { signal });
        const content = await c.skills.download(skillRef(name), { signal });
        if (signal.aborted) return;
        setSkill(skill);
        setFiles(
          new Map(
            [...content.files]
              .sort((a, b) => a.path.localeCompare(b.path))
              .map((file) => [file.path, openFile(file.data, file.executable)]),
          ),
        );
        select("SKILL.md");
      } catch (error) {
        if (!signal.aborted) setError(ConnectError.from(error).rawMessage);
      }
    })();
    return () => controller.abort();
  }, [c, name, attempt]);

  async function save() {
    if (busy || !skill) return;
    setBusy(true);
    setError("");
    try {
      const next = await c.skills.patch({
        ref: skillRef(name),
        dateUpdated: skill.dateUpdated,
        ...(await skillContents(
          c,
          [...files].map(([path, file]) => ({
            path,
            data: fileBytes(file),
            executable: file.executable,
          })),
        )),
      });
      saved(next);
      dialog.dismiss();
    } catch (error) {
      const failure = ConnectError.from(error);
      setError(
        failure.code === Code.Aborted
          ? t(
              "This skill was changed since you opened it. Copy what you need, then open it again.",
            )
          : failure.rawMessage,
      );
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog
      className={styles.dialog}
      open={dialog.open}
      onClose={dialog.dismiss}
      onClosed={dialog.onClosed}
      // A stray click must not lose what was typed.
      dismissible={!busy && !dirty}
      initialFocus={closeButton}
    >
      <DialogHeader>
        <DialogTitle>{t("Files of {name}", { name })}</DialogTitle>
      </DialogHeader>
      <DialogBody
        className={styles.body}
        aria-busy={(!skill && !error) || busy}
      >
        {!skill && !error && <div role="status">{t("Loading…")}</div>}
        {error && <ErrorNotice error={error} local />}
        {!skill && error && (
          <Button onClick={() => setAttempt((n) => n + 1)}>{t("Retry")}</Button>
        )}
        {skill && (
          <>
            <FileSetEditor
              files={files}
              change={(files) => {
                setFiles(files);
                setDirty(true);
              }}
              selected={selected}
              select={select}
              required="SKILL.md"
              readOnly={readOnly}
              busy={busy}
            />
            <small>
              {readOnly
                ? t("This skill is kept at the hub. Change it there.")
                : t("Sessions see a change from their next agent start.")}
            </small>
          </>
        )}
      </DialogBody>
      <DialogFooter>
        {!readOnly && (
          <Button
            loading={busy}
            disabled={busy || !dirty}
            onClick={() => void save()}
          >
            {t("Save")}
          </Button>
        )}
        <Button ref={closeButton} disabled={busy} onClick={dialog.dismiss}>
          {readOnly || !dirty ? t("Close") : t("Discard changes")}
        </Button>
      </DialogFooter>
    </Dialog>
  );
}
