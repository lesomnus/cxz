import { type FormEvent, useEffect, useId, useState } from "react";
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
import type { Connection } from "#src/shared/api/connection.ts";
import { changeHost, type HostAccess } from "#src/shared/api/host.ts";
import { ConfirmationDialog } from "#src/shared/components/confirmation-dialog.tsx";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import { ResourceFields } from "#src/shared/components/resource-fields.tsx";
import editorStyles from "#src/shared/editor/file-set-editor.module.css";
import { SourceEditor } from "#src/shared/editor/source-editor.tsx";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { HostTopic } from "./host-topic";
import styles from "./installation-settings.module.css";

type Settings = {
  mode: string;
  image: string;
  override: string;
  /** What the settings were when these began as a copy of them. */
  revision: string;
};
type EngineDocument = {
  mode: string;
  image: string;
  /** Whether there is an override; what it says is asked for apart. */
  overridden: boolean;
  default_image: string;
  override_locked?: string;
  host_only: string[];
  revision: string;
  error?: string;
};

/** What the host has the shared engine run with, apart from what runs now. */
export function HostEngine({
  c,
  access,
}: {
  c: Connection;
  access?: HostAccess;
}) {
  const [dialog, setDialog] = useState<"edit" | "apply">();
  const close = () => setDialog(undefined);
  return (
    <HostTopic<EngineDocument>
      c={c}
      access={access}
      topic="engine"
      title={t("Engine settings")}
      commands={[
        ["cxz edit", t("Edits docker.mode, docker.image and docker.compose.")],
        [
          "cxz docker up",
          t(
            "Applies them. Other settings than before restart the engine and end what runs in it.",
          ),
        ],
      ]}
    >
      {(engine, { changes, busy, error, act }) => (
        <>
          <p className={styles.note}>
            {t(
              "What this installation's host has saved for the Docker engine above. The engine itself keeps what was applied last.",
            )}
          </p>
          <ResourceFields
            rows={[
              [t("Mode"), engine.mode],
              {
                label: t("Image"),
                value:
                  engine.image ||
                  t("{image} (default)", { image: engine.default_image }),
                fullWidth: true,
              },
              [
                t("Override"),
                engine.override_locked
                  ? t("Edited on the host")
                  : engine.overridden
                    ? t("Set")
                    : t("None"),
              ],
            ]}
          />
          {engine.override_locked && (
            <p className={styles.note}>{engine.override_locked}</p>
          )}
          {engine.error && <ErrorNotice error={engine.error} local />}
          {changes && (
            <div className={styles.actions}>
              <Button disabled={busy} onClick={() => setDialog("edit")}>
                {t("Edit engine settings")}
              </Button>
              <Button
                disabled={busy || !!engine.error}
                onClick={() => setDialog("apply")}
              >
                {t("Apply to the engine")}
              </Button>
            </div>
          )}
          {dialog === "edit" && (
            <EngineDialog
              c={c}
              engine={engine}
              failure={error}
              save={(settings) =>
                act(async () => {
                  await changeHost(c, "engine", settings);
                  return t("Saved on the host. The engine is unchanged yet.");
                })
              }
              close={close}
            />
          )}
          {dialog === "apply" && (
            <ConfirmationDialog
              title={t("Apply to the engine")}
              confirmLabel={
                engine.mode === "off" ? t("Turn off") : t("Restart and apply")
              }
              failureMessage={error || undefined}
              execute={() =>
                act(async () => {
                  await changeHost(
                    c,
                    "engine/apply",
                    { revision: engine.revision, interrupt: true },
                    "POST",
                  );
                  return t("Engine settings applied.");
                })
              }
              close={close}
            >
              <p>
                {engine.mode === "off"
                  ? t(
                      "The shared engine is removed. Docker builds and containers of every project running in it end now, and projects have no Docker until it is turned on again.",
                    )
                  : t(
                      "If the settings differ from the running engine's, it is restarted: Docker builds and containers of every project running in it end now. A new image is pulled first.",
                    )}
              </p>
              <p>
                {t(
                  "Agents keep running. Images, volumes and build cache are kept.",
                )}
              </p>
            </ConfirmationDialog>
          )}
        </>
      )}
    </HostTopic>
  );
}

function EngineDialog({
  c,
  engine,
  failure,
  save,
  close,
}: {
  c: Connection;
  engine: EngineDocument;
  failure: string;
  save: (settings: Settings) => Promise<boolean>;
  close: () => void;
}) {
  const id = useId();
  const dialog = useDialogClose(close);
  const [revision] = useState(engine.revision);
  const [mode, setMode] = useState(engine.mode);
  const [image, setImage] = useState(engine.image);
  const locked = !!engine.override_locked;
  const [saved, setSaved] = useState(
    locked || !engine.overridden ? "" : undefined,
  );
  const [override, setOverride] = useState("");
  const [unread, setUnread] = useState("");
  useEffect(() => {
    if (saved !== undefined) return;
    let left = false;
    changeHost<{ override: string }>(
      c,
      "engine/open",
      { revision },
      "POST",
    ).then(
      ({ override }) => {
        if (left) return;
        setSaved(override);
        setOverride(override);
      },
      (error: Error) => {
        if (!left) setUnread(error.message);
      },
    );
    return () => {
      left = true;
    };
    // The dialog is of the settings it was opened with.
  }, []);
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || saved === undefined) return;
    setBusy(true);
    setFailed(false);
    const done = await save({ mode, image: image.trim(), override, revision });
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
      dismissible={!busy && override === (saved ?? "")}
      aria-busy={busy}
    >
      <form onSubmit={(event) => void submit(event)} noValidate>
        <DialogHeader>
          <DialogTitle>{t("Edit engine settings")}</DialogTitle>
        </DialogHeader>
        <DialogBody className={editorStyles.body}>
          <Form
            as="fieldset"
            columns={1}
            aria-label={t("Edit engine settings")}
            disabled={busy}
          >
            <FormField label={t("Mode")} htmlFor={`${id}-mode`}>
              <select
                id={`${id}-mode`}
                value={mode}
                onChange={(event) => setMode(event.target.value)}
              >
                <option value="dind">dind</option>
                <option value="off">off</option>
              </select>
            </FormField>
            <FormField label={t("Image")} htmlFor={`${id}-image`}>
              <input
                id={`${id}-image`}
                value={image}
                autoComplete="off"
                placeholder={engine.default_image}
                onChange={(event) => setImage(event.target.value)}
              />
            </FormField>
          </Form>
          <small>
            {t(
              "The engine runs privileged on the host. Use only an image you trust with that.",
            )}
          </small>
          {unread && <ErrorNotice error={unread} local />}
          {saved === undefined && !unread && <p>{t("Loading…")}</p>}
          {!locked && saved !== undefined && (
            <>
              <span>{t("Compose override of services.dind")}</span>
              <div className={editorStyles.editor} inert={busy}>
                <SourceEditor
                  path="docker-engine.yaml"
                  ariaLabel={t("Compose override of services.dind")}
                  value={override}
                  onChange={setOverride}
                />
              </div>
              <small>
                {t("Changed on the host only: {options}.", {
                  options: engine.host_only.join(", "),
                })}
              </small>
            </>
          )}
          {failed && <ErrorNotice error={failure} local />}
        </DialogBody>
        <DialogFooter>
          <Button
            type="submit"
            loading={busy}
            disabled={busy || saved === undefined}
          >
            {t("Save")}
          </Button>
          <Button type="button" disabled={busy} onClick={dialog.dismiss}>
            {t("Cancel")}
          </Button>
        </DialogFooter>
      </form>
    </Dialog>
  );
}
