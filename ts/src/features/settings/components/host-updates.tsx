import { useState } from "react";
import { Button } from "@lesomnus/nox";
import type { Connection } from "#src/shared/api/connection.ts";
import { changeHost, type HostAccess } from "#src/shared/api/host.ts";
import { ConfirmationDialog } from "#src/shared/components/confirmation-dialog.tsx";
import { ResourceFields } from "#src/shared/components/resource-fields.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { HostTopic } from "./host-topic";
import styles from "./installation-settings.module.css";

type Mode = "self" | "hub" | "manual";
type UpdatePolicy = {
  enabled: boolean;
  /** Who starts updates; absent from an installation older than the choice. */
  mode?: Mode;
  /** The hub that was agreed to, and the one that could be. */
  hub?: string;
  attached_hub?: string;
  channel: string;
  pinned?: string;
  held_by_environment?: boolean;
  update: { state?: string; reason?: string; checked_at?: string };
};

/** Who starts the installation's updates; which version it runs is the host's. */
export function HostUpdates({
  c,
  access,
}: {
  c: Connection;
  access?: HostAccess;
}) {
  const [resuming, setResuming] = useState(false);
  const [following, setFollowing] = useState(false);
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
        [
          "cxz self-update mode --server",
          t("Shows who starts updates; add self, hub or manual to set it."),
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
        const choose = (mode: Mode) =>
          act(async () => {
            await changeHost(c, "updates", { mode });
            switch (mode) {
              case "self":
                return t("Automatic updates are on.");
              case "hub":
                return t("Updates are started from the hub now.");
              case "manual":
                return t("Updates are started on the host only now.");
            }
          });
        const resume = () => (policy.mode ? choose("self") : set(true));
        const follows = policy.mode === "hub";
        // Another hub than the one agreed to is agreed to anew.
        const hub =
          policy.mode && !(follows && policy.hub === policy.attached_hub)
            ? policy.attached_hub
            : undefined;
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
                ...(policy.mode
                  ? [
                      [
                        t("Updates are started"),
                        follows
                          ? t("from the hub {hub}", { hub: policy.hub ?? "" })
                          : policy.mode === "self"
                            ? t("by itself")
                            : t("by hand on the host"),
                      ] as const,
                    ]
                  : []),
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
                  <Button
                    disabled={busy}
                    onClick={() =>
                      void (policy.mode ? choose("manual") : set(false))
                    }
                  >
                    {t("Pause automatic updates")}
                  </Button>
                ) : (
                  <Button disabled={busy} onClick={() => setResuming(true)}>
                    {t("Resume automatic updates")}
                  </Button>
                )}
                {hub && (
                  <Button disabled={busy} onClick={() => setFollowing(true)}>
                    {t("Let the hub start updates")}
                  </Button>
                )}
                {follows && (
                  <Button disabled={busy} onClick={() => void choose("manual")}>
                    {t("Take no updates from the hub")}
                  </Button>
                )}
              </div>
            )}
            {resuming && (
              <ConfirmationDialog
                title={t("Resume automatic updates")}
                confirmLabel={t("Resume")}
                failureMessage={error || undefined}
                execute={resume}
                close={() => setResuming(false)}
              >
                <p>
                  {t(
                    "A new version on the channel is then installed by itself. It restarts the Manager and agents once their sessions are idle, and running work is waited for.",
                  )}
                </p>
              </ConfirmationDialog>
            )}
            {following && hub && (
              <ConfirmationDialog
                title={t("Let the hub start updates")}
                confirmLabel={t("Allow")}
                failureMessage={error || undefined}
                execute={() => choose("hub")}
                close={() => setFollowing(false)}
              >
                <p>
                  {t(
                    "Whoever owns this node on {hub}, and that hub's administrators, may then have it updated to a newer version of its channel. It does not update by itself anymore.",
                    { hub },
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
