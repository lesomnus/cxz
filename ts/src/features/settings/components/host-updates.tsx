import { useState } from "react";
import { Button } from "@lesomnus/nox";
import type { Connection } from "#src/shared/api/connection.ts";
import { changeHost, type HostAccess } from "#src/shared/api/host.ts";
import { ConfirmationDialog } from "#src/shared/components/confirmation-dialog.tsx";
import { ResourceFields } from "#src/shared/components/resource-fields.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { HostTopic } from "./host-topic";
import styles from "./installation-settings.module.css";

type UpdatePolicy = {
  enabled: boolean;
  channel: string;
  pinned?: string;
  held_by_environment?: boolean;
  update: { state?: string; reason?: string; checked_at?: string };
};

/** Whether the installation updates itself; which version it runs is the host's. */
export function HostUpdates({
  c,
  access,
}: {
  c: Connection;
  access?: HostAccess;
}) {
  const [resuming, setResuming] = useState(false);
  return (
    <HostTopic<UpdatePolicy>
      c={c}
      access={access}
      topic="updates"
      title={t("Automatic updates")}
      commands={[
        [
          "cxz self-update disable --server",
          t("Pauses automatic updates; enable resumes them."),
        ],
      ]}
    >
      {(policy, { changes, busy, error, act }) => {
        const set = (enabled: boolean) =>
          act(async () => {
            await changeHost(c, "updates", { enabled });
            return enabled
              ? t("Automatic updates are on.")
              : t("Automatic updates are paused.");
          });
        const checked = policy.update.checked_at;
        return (
          <>
            <ResourceFields
              rows={[
                [
                  t("Automatic updates"),
                  policy.enabled && !policy.held_by_environment
                    ? t("On")
                    : t("Paused"),
                ],
                [t("Channel"), policy.channel],
                [
                  t("Last checked"),
                  checked ? new Date(checked).toLocaleString() : t("Never"),
                ],
                ...(policy.update.reason
                  ? [
                      {
                        label: t("Last result"),
                        value: policy.update.reason,
                        fullWidth: true,
                      },
                    ]
                  : []),
              ]}
            />
            {policy.pinned && (
              <p className={styles.note}>
                {t(
                  "Pinned to {version}, so nothing updates by itself. Unpin it on the host with cxz use --unpin.",
                  { version: policy.pinned },
                )}
              </p>
            )}
            {policy.held_by_environment && (
              <p className={styles.note}>
                {t(
                  "This installation was made with CXZ_AUTO_UPDATE off, which only installing it again on the host changes.",
                )}
              </p>
            )}
            <p className={styles.note}>
              {t(
                "The channel, the version and applying an update are chosen on the host.",
              )}
            </p>
            {changes && !policy.pinned && !policy.held_by_environment && (
              <div className={styles.actions}>
                {policy.enabled ? (
                  <Button disabled={busy} onClick={() => void set(false)}>
                    {t("Pause automatic updates")}
                  </Button>
                ) : (
                  <Button disabled={busy} onClick={() => setResuming(true)}>
                    {t("Resume automatic updates")}
                  </Button>
                )}
              </div>
            )}
            {resuming && (
              <ConfirmationDialog
                title={t("Resume automatic updates")}
                confirmLabel={t("Resume")}
                failureMessage={error || undefined}
                execute={() => set(true)}
                close={() => setResuming(false)}
              >
                <p>
                  {t(
                    "A new version on the channel is then installed by itself. It restarts the Manager and agents once their sessions are idle, and running work is waited for.",
                  )}
                </p>
              </ConfirmationDialog>
            )}
          </>
        );
      }}
    </HostTopic>
  );
}
