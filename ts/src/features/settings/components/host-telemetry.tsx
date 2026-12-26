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
} from "@lesomnus/nox";
import type { Connection } from "#src/shared/api/connection.ts";
import { changeHost, type HostAccess } from "#src/shared/api/host.ts";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import { ResourceFields } from "#src/shared/components/resource-fields.tsx";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { installCommand } from "../install-scope";
import { HostCommands } from "./host-commands";
import { HostTopic } from "./host-topic";
import styles from "./installation-settings.module.css";

type Limits = { retention_days: number; queue_mib: number };
type Service = { state: string } & Partial<Limits>;
type UsageCollection = Limits & {
  revision: string;
  enabled_ignored?: boolean;
  /** What the Manager was installed with. */
  manager?: Limits;
  pending: boolean;
  database: Service;
  collector: Service;
  workspace_root?: string;
  image?: string;
  error?: string;
};

const days = (count: number) =>
  count === 1 ? t("1 day") : t("{count} days", { count });
const size = (count: number) => t("{size} MiB", { size: count });

/** How usage is collected, as it is set and as it is in force. */
export function HostTelemetry({
  c,
  access,
}: {
  c: Connection;
  access?: HostAccess;
}) {
  const [editing, setEditing] = useState(false);
  return (
    <HostTopic<UsageCollection>
      c={c}
      access={access}
      topic="telemetry"
      title={t("Usage collection")}
      commands={[
        [
          "cxz edit",
          t("Edits telemetry.retention_days and telemetry.queue_mib."),
        ],
      ]}
    >
      {(usage, { changes, busy, error, act }) => {
        const { manager, database, collector } = usage;
        const following =
          !!manager &&
          !usage.pending &&
          ((database.retention_days !== undefined &&
            database.retention_days !== usage.retention_days) ||
            collector.queue_mib !== usage.queue_mib ||
            database.state !== "running" ||
            collector.state !== "running");
        const service = (state: string, value?: string) =>
          value ? `${state} · ${value}` : state;
        return (
          <>
            <p className={styles.note}>
              {t(
                "The token counts and costs behind the usage pages, kept in this installation. Collection is always on.",
              )}
            </p>
            <ResourceFields
              rows={[
                [t("Kept for"), days(usage.retention_days)],
                [t("Queue on disk"), size(usage.queue_mib)],
                [
                  t("In the Manager"),
                  manager
                    ? `${days(manager.retention_days)} · ${size(manager.queue_mib)}`
                    : t("Unknown"),
                ],
                [
                  "ClickHouse",
                  service(
                    database.state,
                    database.retention_days
                      ? days(database.retention_days)
                      : undefined,
                  ),
                ],
                [
                  "Collector",
                  service(
                    collector.state,
                    collector.queue_mib ? size(collector.queue_mib) : undefined,
                  ),
                ],
              ]}
            />
            {usage.enabled_ignored && (
              <p>
                {t(
                  "settings.jsonc has telemetry.enabled off. It no longer has an effect.",
                )}
              </p>
            )}
            {usage.error && <ErrorNotice error={usage.error} local />}
            {usage.pending && (
              <>
                <p>
                  {t(
                    "Not applied yet. These settings take effect when the Manager is installed again, on the host:",
                  )}
                </p>
                {usage.workspace_root && usage.image && (
                  <HostCommands
                    commands={[
                      [
                        installCommand(usage.workspace_root, usage.image),
                        t(
                          "Replaces the Manager with the same image. Run it when no work is in progress.",
                        ),
                      ],
                    ]}
                  />
                )}
              </>
            )}
            {following && (
              <p>
                {t(
                  "The Manager has these settings, and ClickHouse or the Collector does not follow them yet. The Manager keeps trying.",
                )}
              </p>
            )}
            {changes && (
              <div className={styles.actions}>
                <Button disabled={busy} onClick={() => setEditing(true)}>
                  {t("Edit usage collection")}
                </Button>
              </div>
            )}
            {editing && (
              <LimitsDialog
                usage={usage}
                failure={error}
                save={(limits) =>
                  act(async () => {
                    const { pending } = await changeHost<UsageCollection>(
                      c,
                      "telemetry",
                      limits,
                    );
                    return pending
                      ? t("Saved on the host, and not applied yet.")
                      : t("Saved on the host.");
                  })
                }
                close={() => setEditing(false)}
              />
            )}
          </>
        );
      }}
    </HostTopic>
  );
}

function LimitsDialog({
  usage,
  failure,
  save,
  close,
}: {
  usage: UsageCollection;
  failure: string;
  save: (limits: Limits & { revision: string }) => Promise<boolean>;
  close: () => void;
}) {
  const id = useId();
  const dialog = useDialogClose(close);
  // The dialog is of the settings it was opened with.
  const [opened] = useState(usage);
  const [retention, setRetention] = useState(`${opened.retention_days}`);
  const [queue, setQueue] = useState(`${opened.queue_mib}`);
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const limits = {
    retention_days: Number(retention),
    queue_mib: Number(queue),
  };
  const valid = (value: number, most: number) =>
    Number.isInteger(value) && value >= 1 && value <= most;
  const ok =
    valid(limits.retention_days, 3660) && valid(limits.queue_mib, 1024);
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy || !ok) return;
    setBusy(true);
    setFailed(false);
    const done = await save({ ...limits, revision: opened.revision });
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
          <DialogTitle>{t("Edit usage collection")}</DialogTitle>
        </DialogHeader>
        <DialogBody className={styles.dialog}>
          <Form
            as="fieldset"
            columns={1}
            aria-label={t("Edit usage collection")}
            disabled={busy}
          >
            <FormField label={t("Days to keep")} htmlFor={`${id}-days`}>
              <input
                id={`${id}-days`}
                type="number"
                min={1}
                max={3660}
                value={retention}
                onChange={(event) => setRetention(event.target.value)}
              />
            </FormField>
            <FormField label={t("Queue on disk (MiB)")} htmlFor={`${id}-queue`}>
              <input
                id={`${id}-queue`}
                type="number"
                min={1}
                max={1024}
                value={queue}
                onChange={(event) => setQueue(event.target.value)}
              />
            </FormField>
          </Form>
          <small>
            {t("Between 1 and 3660 days, and between 1 and 1024 MiB.")}
          </small>
          {limits.retention_days < opened.retention_days && (
            <p>
              {t("Once applied, usage older than this is permanently removed.")}
            </p>
          )}
          {failed && <ErrorNotice error={failure} local />}
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={busy} disabled={busy || !ok}>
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
