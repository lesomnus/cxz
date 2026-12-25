import { type FormEvent, useId, useState } from "react";
import {
  Button,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Form,
  FormField,
  SegmentedControl,
} from "@lesomnus/nox";
import { McpKind, type McpEntry } from "#gen/cxz/mcp_pb";
import { Checkbox } from "#src/shared/components/checkbox.tsx";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import {
  draftOf,
  problemOf,
  putRequest,
  secretRow,
  type SecretRow,
  type ServerDraft,
} from "./mcp-data";
import styles from "./mcp.module.css";

/** Registers a server, or changes the definition of one. */
export function McpServerDialog({
  entry,
  taken,
  store,
  close,
}: {
  entry?: McpEntry;
  taken: (id: string) => boolean;
  store: (request: ReturnType<typeof putRequest>) => Promise<void>;
  close: () => void;
}) {
  useLocale();
  const dialog = useDialogClose(close);
  const id = useId();
  const [draft, setDraft] = useState(() => draftOf(entry));
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const http = draft.kind === McpKind.HTTP;
  const set = (change: Partial<ServerDraft>) =>
    setDraft((draft) => ({ ...draft, ...change }));
  const title = entry ? t("Edit MCP server") : t("Add MCP server");

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy) return;
    const problem = problemOf(draft, (id) => !entry && taken(id));
    setError(problem ?? "");
    if (problem) return;
    setBusy(true);
    try {
      await store(putRequest(draft, entry));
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
      <form onSubmit={submit} autoComplete="off">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
        </DialogHeader>
        <DialogBody className={styles.dialog}>
          <Form as="fieldset" columns={2} disabled={busy} aria-label={title}>
            <FormField label={t("Connection")} fullWidth>
              <SegmentedControl
                label={t("Connection")}
                value={String(draft.kind)}
                disabled={busy}
                options={[
                  { value: String(McpKind.STDIO), label: t("Command (stdio)") },
                  { value: String(McpKind.HTTP), label: t("URL (HTTP)") },
                ]}
                onChange={(kind) =>
                  set({
                    kind:
                      kind === String(McpKind.HTTP)
                        ? McpKind.HTTP
                        : McpKind.STDIO,
                  })
                }
              />
            </FormField>
            <FormField label="ID" htmlFor={`${id}-id`} required>
              <input
                id={`${id}-id`}
                required
                readOnly={!!entry}
                maxLength={64}
                spellCheck={false}
                autoCapitalize="none"
                value={draft.id}
                placeholder="playwright"
                onChange={(event) => set({ id: event.target.value })}
              />
            </FormField>
            <FormField label={t("Name")} htmlFor={`${id}-name`}>
              <input
                id={`${id}-name`}
                maxLength={100}
                value={draft.name}
                placeholder={draft.id || "Playwright"}
                onChange={(event) => set({ name: event.target.value })}
              />
            </FormField>
            {http ? (
              <FormField label="URL" htmlFor={`${id}-url`} fullWidth required>
                <input
                  id={`${id}-url`}
                  type="url"
                  required
                  value={draft.url}
                  placeholder="https://example.com/mcp"
                  onChange={(event) => set({ url: event.target.value })}
                />
              </FormField>
            ) : (
              <>
                <FormField
                  label={t("Command")}
                  htmlFor={`${id}-command`}
                  fullWidth
                  required
                >
                  <input
                    id={`${id}-command`}
                    required
                    spellCheck={false}
                    autoCapitalize="none"
                    value={draft.command}
                    placeholder="npx"
                    onChange={(event) => set({ command: event.target.value })}
                  />
                </FormField>
                <FormField
                  label={t("Arguments, one in each line")}
                  htmlFor={`${id}-args`}
                  fullWidth
                >
                  <textarea
                    id={`${id}-args`}
                    rows={3}
                    spellCheck={false}
                    autoCapitalize="none"
                    value={draft.args}
                    placeholder={"-y\n@playwright/mcp"}
                    onChange={(event) => set({ args: event.target.value })}
                  />
                </FormField>
              </>
            )}
          </Form>
          {http ? (
            <Secrets
              title={t("Headers")}
              add={t("Add header")}
              rows={draft.headers}
              busy={busy}
              change={(headers) => set({ headers })}
            />
          ) : (
            <Secrets
              title={t("Environment")}
              add={t("Add variable")}
              rows={draft.env}
              busy={busy}
              change={(env) => set({ env })}
            />
          )}
          <p className={styles.hint}>
            {t(
              "Values are stored at the Manager and not shown again. Keep credentials out of names, arguments and URLs, which are.",
            )}
          </p>
          <p className={styles.warning} role="note">
            {http
              ? t(
                  "Agents send their requests and these headers to this URL. Its tools are as trustworthy as whoever runs it.",
                )
              : t(
                  "This command runs in the container of every project that has the server on, with its files and network access. Add only what you would run there yourself.",
                )}
          </p>
          {!entry && (
            <div className={styles.option}>
              <Checkbox
                checked={draft.enabled}
                onChange={(event) => set({ enabled: event.target.checked })}
                aria-label={t("On by default")}
              />
              <span>
                {t("On by default")}
                <small className={styles.hint}>
                  {t(
                    "Every project here then has it, unless one decides otherwise.",
                  )}
                </small>
              </span>
            </div>
          )}
          {error && <ErrorNotice error={error} local />}
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={busy} disabled={busy}>
            {entry ? t("Save") : t("Add")}
          </Button>
          <Button type="button" onClick={dialog.dismiss} disabled={busy}>
            {t("Cancel")}
          </Button>
        </DialogFooter>
      </form>
    </Dialog>
  );
}

function Secrets({
  title,
  add,
  rows,
  busy,
  change,
}: {
  title: string;
  add: string;
  rows: SecretRow[];
  busy: boolean;
  change: (rows: SecretRow[]) => void;
}) {
  const edit = (key: number, next: Partial<SecretRow>) =>
    change(rows.map((row) => (row.key === key ? { ...row, ...next } : row)));
  return (
    <fieldset className={styles.secrets} disabled={busy}>
      <legend>{title}</legend>
      {rows.map(({ key, name, value, stored }) => (
        <div key={key} className={styles.secret}>
          <input
            aria-label={t("Name")}
            readOnly={stored}
            spellCheck={false}
            autoCapitalize="none"
            value={name}
            onChange={(event) => edit(key, { name: event.target.value })}
          />
          <input
            type="password"
            // Browsers offer to fill or keep anything less.
            autoComplete="new-password"
            aria-label={name ? t("Value of {name}", { name }) : t("Value")}
            value={value}
            placeholder={stored ? t("Stored. Leave empty to keep.") : undefined}
            onChange={(event) => edit(key, { value: event.target.value })}
          />
          <Button
            type="button"
            aria-label={name ? t("Remove {name}", { name }) : t("Remove")}
            onClick={() => change(rows.filter((row) => row.key !== key))}
          >
            {t("Remove")}
          </Button>
        </div>
      ))}
      <Button
        type="button"
        className={styles.add}
        onClick={() => change([...rows, secretRow()])}
      >
        {add}
      </Button>
    </fieldset>
  );
}
