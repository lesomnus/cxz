import { type FormEvent, useRef, useState } from "react";
import {
  Button,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@lesomnus/nox";
import {
  type HubSkill,
  type HubSkills,
  readSkill,
} from "#src/shared/api/hub-skills.ts";
import { Checkbox } from "#src/shared/components/checkbox.tsx";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import styles from "./hub.module.css";

/** Takes a skill's directory, or its files, and stores it whole. */
export function SkillAddDialog({
  api,
  skills,
  added,
  failed,
  close,
}: {
  api: HubSkills;
  skills: readonly HubSkill[];
  added: () => void;
  failed: (error: unknown) => void;
  close: () => void;
}) {
  useLocale();
  const dialog = useDialogClose(close);
  const folder = useRef<HTMLInputElement>(null);
  const files = useRef<HTMLInputElement>(null);
  const [skill, setSkill] = useState<Awaited<ReturnType<typeof readSkill>>>();
  const [enabled, setEnabled] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const replaces = skills.some(
    (item) => !item.erased && item.name === skill?.name,
  );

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
      await api.put(skill.name, skill.files, replaces ? undefined : enabled);
      added();
      dialog.dismiss();
    } catch (error) {
      setError(error instanceof Error ? error.message : String(error));
      failed(error);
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
                <p>
                  {t(
                    "The hub already has {name}. This replaces it, on every node of yours too.",
                    { name: skill.name },
                  )}
                </p>
              ) : (
                <div className={styles.option}>
                  <Checkbox
                    checked={enabled}
                    onChange={(event) => setEnabled(event.target.checked)}
                    aria-label={t("On by default")}
                  />
                  <span>
                    {t("On by default")}
                    <small className={styles.hint}>
                      {t(
                        "Its name and description then reach every session on every node, unless a project or session decides otherwise.",
                      )}
                    </small>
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
