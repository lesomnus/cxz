import { type FormEvent, useState } from "react";
import { Button, Switch, ValueMenu } from "@lesomnus/nox";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import type { FileDraft } from "./file-draft";
import { SourceEditor } from "./source-editor";
import styles from "./file-set-editor.module.css";

export type FileSet = ReadonlyMap<string, FileDraft>;

/** A small directory, edited one file at a time. Saving it is the caller's. */
export function FileSetEditor({
  files,
  change,
  selected,
  select,
  required,
  single = false,
  readOnly = false,
  busy = false,
}: {
  files: FileSet;
  change: (files: FileSet) => void;
  selected: string;
  select: (path: string) => void;
  /** The file the directory is nothing without. */
  required?: string;
  /** One fixed file: there is nothing to choose, add or delete. */
  single?: boolean;
  readOnly?: boolean;
  busy?: boolean;
}) {
  const [newName, setNewName] = useState("");
  const [error, setError] = useState("");
  const file = files.get(selected);
  const put = (path: string, file: FileDraft) =>
    change(new Map(files).set(path, file));

  function add(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const path = newName.trim();
    if (
      !path ||
      files.has(path) ||
      /[\\:\x00-\x1f]/u.test(path) ||
      path.split("/").some((part) => !part || part === "." || part === "..")
    ) {
      setError(t("Enter a new relative file path."));
      return;
    }
    put(path, {
      data: new Uint8Array(),
      text: "",
      executable: false,
    });
    select(path);
    setNewName("");
    setError("");
  }
  function remove() {
    const next = new Map(files);
    next.delete(selected);
    change(next);
    select(next.keys().next().value ?? "");
  }

  return (
    <>
      {!single && (
        <div className={styles.actions}>
          {files.size > 0 && (
            <ValueMenu
              label={t("Files")}
              value={selected}
              options={[...files.keys()].map((value) => ({
                value,
                label: value,
              }))}
              choose={select}
              disabled={busy}
            />
          )}
          {file && (
            <>
              <Switch
                label={t("Executable")}
                checked={file.executable}
                onChange={(executable) =>
                  put(selected, { ...file, executable })
                }
                disabled={busy || readOnly}
              />
              <span>{t("Executable")}</span>
              {!readOnly && (
                <Button
                  onClick={remove}
                  disabled={busy || selected === required}
                >
                  {t("Delete")}
                </Button>
              )}
            </>
          )}
        </div>
      )}
      {!single && !readOnly && (
        <form className={styles.add} onSubmit={add}>
          <input
            aria-label={t("New file path")}
            placeholder="scripts/setup.sh"
            value={newName}
            maxLength={1024}
            onChange={(event) => setNewName(event.target.value)}
            disabled={busy}
          />
          <Button type="submit" disabled={busy || !newName.trim()}>
            {t("Add file")}
          </Button>
        </form>
      )}
      {error && <ErrorNotice error={error} />}
      {file && (
        <div className={styles.editor} inert={busy}>
          {file.text === undefined ? (
            <p>
              {readOnly
                ? t("This is a binary file.")
                : t(
                    "This binary file will be preserved when you apply changes.",
                  )}
            </p>
          ) : (
            <SourceEditor
              key={selected}
              path={selected}
              ariaLabel={selected}
              value={file.text}
              readOnly={readOnly}
              onChange={(text) =>
                put(selected, { ...file, text, edited: true })
              }
            />
          )}
        </div>
      )}
    </>
  );
}
