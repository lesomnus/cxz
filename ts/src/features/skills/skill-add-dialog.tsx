import { type FormEvent, useEffect, useId, useRef, useState } from "react";
import {
  Button,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Form,
  FormField,
} from "@lesomnus/nox";
import type { SkillInspection } from "#gen/cxz/skill_svc_pb";
import { Checkbox } from "#src/shared/components/checkbox.tsx";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import {
  inMiB,
  maxArchiveBytes,
  type PickedSkill,
  readSkill,
  type SkillArchive,
  type SkillToStore,
} from "#src/shared/content/skill-files.ts";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import { SkillArchiveView } from "./skill-archive-view";
import styles from "./skills.module.css";

/** Takes a skill's directory, its files or an archive, and stores it whole in a library. */
export function SkillAddDialog({
  has,
  store,
  inspect,
  fetches,
  from,
  replaceNote,
  enabledHint,
  close,
}: {
  has: (name: string) => boolean;
  /** Without `enabled` it replaces one that is there, which stays as it is. */
  store: (skill: SkillToStore, enabled?: boolean) => Promise<void>;
  /** What an archive has. With a digest it is that archive or an error. */
  inspect: (
    archive: SkillArchive,
    path?: string,
    digest?: string,
  ) => Promise<SkillInspection>;
  /** Whether the library's machine fetches archives from a URL. */
  fetches?: boolean;
  /** Where a skill came from. That is read at once, to look for an update. */
  from?: { name: string; url: string; path: string; digest: string };
  replaceNote: (name: string) => string;
  /** What being on by default means in this library. */
  enabledHint: string;
  close: () => void;
}) {
  useLocale();
  const dialog = useDialogClose(close);
  const folder = useRef<HTMLInputElement>(null);
  const files = useRef<HTMLInputElement>(null);
  const archives = useRef<HTMLInputElement>(null);
  const urlId = useId();
  const [picked, setPicked] = useState<PickedSkill>();
  const [url, setUrl] = useState(from?.url ?? "");
  const [reading, setReading] = useState(false);
  // The read whose answer is waited for; one of a URL edited since is not.
  const read = useRef(0);
  const [seen, setSeen] = useState<{
    archive: SkillArchive;
    found: SkillInspection;
  }>();
  const [enabled, setEnabled] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const skill: SkillToStore | undefined = picked ?? archived(seen);
  const replaces = !!skill && has(skill.name);
  const problem = seen?.found.chosen?.problem;
  const same =
    !!from && !!skill && "digest" in skill && skill.digest === from.digest;

  async function pick(input: HTMLInputElement) {
    const picked = Array.from(input.files ?? []);
    input.value = "";
    if (!picked.length) return;
    setPicked(undefined);
    setSeen(undefined);
    setError("");
    try {
      setPicked(await readSkill(picked));
    } catch (error) {
      setError(error instanceof Error ? error.message : String(error));
    }
  }
  async function look(
    archive: SkillArchive,
    path?: string,
    digest?: string,
  ): Promise<void> {
    const current = ++read.current;
    setReading(true);
    setPicked(undefined);
    if (!digest) setSeen(undefined);
    setError("");
    try {
      const found = await inspect(archive, path, digest);
      if (read.current === current) setSeen({ archive, found });
    } catch (error) {
      if (read.current === current)
        setError(error instanceof Error ? error.message : String(error));
    } finally {
      if (read.current === current) setReading(false);
    }
  }
  const lookAtUrl = useRef(() => {});
  lookAtUrl.current = () => void look({ url: url.trim() }, from?.path);
  const again = !!from;
  useEffect(() => {
    if (again) lookAtUrl.current();
  }, [again]);
  async function pickArchive(input: HTMLInputElement) {
    const [file] = Array.from(input.files ?? []);
    input.value = "";
    if (!file) return;
    if (file.size > maxArchiveBytes) {
      setPicked(undefined);
      setSeen(undefined);
      setError(
        t(
          "The archive has {size} MiB. One that is uploaded holds at most 32 MiB. Unpack it and choose the skill's folder.",
          { size: inMiB(file.size) },
        ),
      );
      return;
    }
    await look({ data: file });
  }
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || reading || !skill || problem || same) return;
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
          <DialogTitle>
            {from ? t("Look for an update") : t("Add skill")}
          </DialogTitle>
        </DialogHeader>
        <DialogBody className={styles.dialog}>
          {from ? (
            <p>
              {t(
                "This reads the URL that {name} came from. Nothing is replaced before you confirm it. If the URL needed something after ?, type that again.",
                { name: from.name },
              )}
            </p>
          ) : (
            <>
              <p>
                {t(
                  "Choose the skill's folder, the one with its SKILL.md, or a zip or tar.gz of it. A skill of the same name is replaced whole.",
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
                <Button
                  type="button"
                  disabled={busy || reading}
                  onClick={() => archives.current?.click()}
                >
                  {t("Choose archive")}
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
              <input
                type="file"
                hidden
                accept=".zip,.tgz,.gz,.skill"
                aria-label={t("Choose archive")}
                ref={archives}
                onChange={(event) => void pickArchive(event.currentTarget)}
              />
            </>
          )}
          {fetches && (
            <Form as="fieldset" columns={1} aria-label={t("Archive")}>
              <FormField
                label={
                  from ? t("URL of the archive") : t("Or the URL of an archive")
                }
                htmlFor={urlId}
              >
                <span className={styles.address}>
                  <input
                    id={urlId}
                    type="url"
                    value={url}
                    disabled={busy}
                    autoComplete="off"
                    spellCheck={false}
                    placeholder="https://"
                    onChange={(event) => {
                      setUrl(event.target.value);
                      if (seen && "url" in seen.archive) setSeen(undefined);
                      read.current++;
                      setReading(false);
                    }}
                    onKeyDown={(event) => {
                      // Enter reads it; it stores nothing that was not seen.
                      if (event.key !== "Enter") return;
                      event.preventDefault();
                      if (url.trim() && !reading) lookAtUrl.current();
                    }}
                  />
                  <Button
                    type="button"
                    loading={reading}
                    disabled={busy || reading || !url.trim()}
                    onClick={() => lookAtUrl.current()}
                  >
                    {t("Read")}
                  </Button>
                </span>
              </FormField>
            </Form>
          )}
          {reading && <p role="status">{t("Reading the archive…")}</p>}
          {seen && (
            <SkillArchiveView
              found={seen.found}
              busy={busy || reading}
              choose={(path) =>
                void look(seen.archive, path, digestOf(seen.found))
              }
            />
          )}
          {problem && <ErrorNotice error={problem} local />}
          {picked && (
            <p role="status">
              {t("{name} · files: {count} · {size} KiB", {
                name: picked.name,
                count: picked.files.length,
                size: Math.ceil(picked.bytes / 1024),
              })}
            </p>
          )}
          {skill && !problem && (
            <>
              {same ? (
                <p>{t("The URL still has what is in the library.")}</p>
              ) : replaces ? (
                <p>
                  {from?.name === skill.name && (
                    <>{t("The URL has another archive now.")} </>
                  )}
                  {replaceNote(skill.name)}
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
                    <small className={styles.hint}>{enabledHint}</small>
                  </span>
                </div>
              )}
            </>
          )}
          {error && <ErrorNotice error={error} local />}
        </DialogBody>
        <DialogFooter>
          <Button
            type="submit"
            loading={busy}
            disabled={busy || reading || !skill || !!problem || same}
          >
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

const digestOf = (found: SkillInspection) =>
  found.source?.body.case === "ref" ? found.source.body.value.digest : "";

function archived(seen?: { archive: SkillArchive; found: SkillInspection }) {
  const chosen = seen?.found.chosen;
  if (!seen || !chosen) return undefined;
  return {
    name: chosen.name,
    archive: seen.archive,
    digest: digestOf(seen.found),
    path: chosen.path,
  };
}
