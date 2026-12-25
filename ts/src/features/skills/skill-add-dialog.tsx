import { type FormEvent, useRef, useState } from "react";
import {
  Button,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@lesomnus/nox";
import { Checkbox } from "#src/shared/components/checkbox.tsx";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import {
  type PickedSkill,
  readSkill,
} from "#src/shared/content/skill-files.ts";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import styles from "./skills.module.css";

/** Takes a skill's directory, or its files, and stores it whole in a library. */
export function SkillAddDialog({
  has,
  store,
  replaceNote,
  enabledHint,
  close,
}: {
  has: (name: string) => boolean;
  /** Without `enabled` it replaces one that is there, which stays as it is. */
  store: (skill: PickedSkill, enabled?: boolean) => Promise<void>;
  replaceNote: (name: string) => string;
  /** What being on by default means in this library. */
  enabledHint: string;
  close: () => void;
}) {
  useLocale();
  const dialog = useDialogClose(close);
  const folder = useRef<HTMLInputElement>(null);
  const files = useRef<HTMLInputElement>(null);
  const [skill, setSkill] = useState<PickedSkill>();
  const [enabled, setEnabled] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const replaces = !!skill && has(skill.name);

  async function pick(input: HTMLInputElement) {
    const picked = Array.from(input.files ?? []);
    input.value = "";
    if (!picked.length) return;
    setSkill(undefined);
    setError("");
    try {
      setSkill(await readSkill(picked));
    } catch (error) {
      setError(error instanceof Error ? error.message : String(error));
    }
  }
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || !skill) return;
    setBusy(true);
    setError("");
    try {
      await store(skill, replaces ? undefined : enabled);
      dialog.dismiss();
    } catch (error) {
      setError(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog
      open={dialog.open}
      onClose={dialog.dismiss}
      onClosed={dialog.onClosed}
      dismissible={!busy}
      aria-busy={busy}
    >
      <form onSubmit={submit}>
        <DialogHeader>
          <DialogTitle>{t("Add skill")}</DialogTitle>
        </DialogHeader>
        <DialogBody className={styles.dialog}>
          <p>
            {t(
              "Choose the skill's folder, the one with its SKILL.md. A skill of the same name is replaced whole.",
            )}
          </p>
          <div className={styles.pick}>
            <Button
              type="button"
              disabled={busy}
              onClick={() => folder.current?.click()}
            >
              {t("Choose folder")}
            </Button>
            <Button
              type="button"
              disabled={busy}
              onClick={() => files.current?.click()}
            >
              {t("Choose files")}
            </Button>
          </div>
          <input
            type="file"
            hidden
            multiple
            aria-label={t("Choose folder")}
            ref={(node) => {
              folder.current = node;
              node?.setAttribute("webkitdirectory", "");
            }}
            onChange={(event) => void pick(event.currentTarget)}
          />
          <input
            type="file"
            hidden
            multiple
            aria-label={t("Choose files")}
            ref={files}
            onChange={(event) => void pick(event.currentTarget)}
          />
          {skill && (
            <>
              <p role="status">
                {t("{name} · files: {count} · {size} KiB", {
                  name: skill.name,
                  count: skill.files.length,
                  size: Math.ceil(skill.bytes / 1024),
                })}
              </p>
              {replaces ? (
                <p>{replaceNote(skill.name)}</p>
              ) : (
                <div className={styles.option}>
                  <Checkbox
                    checked={enabled}
                    onChange={(event) => setEnabled(event.target.checked)}
                    aria-label={t("On by default")}
                  />
                  <span>
                    {t("On by default")}
                    <small className={styles.hint}>{enabledHint}</small>
                  </span>
                </div>
              )}
            </>
          )}
          {error && <ErrorNotice error={error} local />}
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={busy} disabled={busy || !skill}>
            {replaces ? t("Replace") : t("Add skill")}
          </Button>
          <Button type="button" onClick={dialog.dismiss} disabled={busy}>
            {t("Cancel")}
          </Button>
        </DialogFooter>
      </form>
    </Dialog>
  );
}
