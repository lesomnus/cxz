import { useState } from "react";
import { Button } from "@lesomnus/nox";
import type { Connection } from "#src/shared/api/connection.ts";
import { changeHost, type HostAccess } from "#src/shared/api/host.ts";
import { ConfirmationDialog } from "#src/shared/components/confirmation-dialog.tsx";
import { DateTime } from "#src/shared/components/date-time.tsx";
import { ResourceFields } from "#src/shared/components/resource-fields.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { HostCommands } from "./host-commands";
import { HostItem, HostTopic } from "./host-topic";
import styles from "./installation-settings.module.css";

type Client = {
  serial: string;
  label: string;
  issued: string;
  expires: string;
  revoked: boolean;
};
type Relay = {
  listen?: string;
  state: string;
  image?: string;
  manager_image?: string;
  needs_refresh: boolean;
  root_fingerprint?: string;
  clients?: Client[];
};

/** The relay that cxz's own clients come in by, and whom it lets in. */
export function HostRelay({
  c,
  access,
}: {
  c: Connection;
  access?: HostAccess;
}) {
  const [stopping, setStopping] = useState(false);
  return (
    <HostTopic<Relay>
      c={c}
      access={access}
      topic="relay"
      title={t("Remote access")}
      commands={[]}
    >
      {(relay, { changes, busy, error, act }) => {
        const running = relay.state === "running";
        // One that `cxz expose up` made and that serves what the Manager does.
        const startable = !!relay.image && relay.image === relay.manager_image;
        return (
          <>
            <p className={styles.note}>
              {t(
                "The relay lets cxz on other machines reach this installation with a certificate. This page does not use it.",
              )}
            </p>
            <ResourceFields
              rows={[
                [
                  t("State"),
                  running
                    ? t("Running")
                    : relay.image
                      ? t("Stopped")
                      : t("Not set up"),
                ],
                [t("Listens on"), relay.listen || "—"],
                ...(relay.root_fingerprint
                  ? [
                      {
                        label: t("Root fingerprint"),
                        value: relay.root_fingerprint,
                        fullWidth: true,
                      },
                    ]
                  : []),
              ]}
            />
            {!!relay.image && !startable && (
              <p>
                {t(
                  "The relay is older than the Manager. Run `cxz expose up` on the host.",
                )}
              </p>
            )}
            {changes && !!relay.image && (
              <div className={styles.actions}>
                {running ? (
                  <Button disabled={busy} onClick={() => setStopping(true)}>
                    {t("Stop")}
                  </Button>
                ) : (
                  <Button
                    disabled={busy || !startable}
                    onClick={() =>
                      void act(async () => {
                        await changeHost(c, "relay/start", {}, "POST");
                        return t("Relay started.");
                      })
                    }
                  >
                    {t("Start")}
                  </Button>
                )}
              </div>
            )}
            <h3>{t("Client certificates")}</h3>
            {relay.clients?.length ? (
              <ul
                className={styles.items}
                aria-label={t("Client certificates")}
              >
                {relay.clients.map((client) => (
                  <HostItem
                    key={client.serial}
                    name={client.label}
                    details={
                      <>
                        {client.revoked
                          ? t("Revoked")
                          : Date.parse(client.expires) < Date.now()
                            ? t("Expired")
                            : t("Valid")}
                        {" · "}
                        {t("Issued")}{" "}
                        <DateTime value={Date.parse(client.issued)} />
                        {" · "}
                        {t("Expires")}{" "}
                        <DateTime value={Date.parse(client.expires)} />
                        {" · "}
                        {client.serial}
                      </>
                    }
                  />
                ))}
              </ul>
            ) : (
              <p>{t("No client has a certificate.")}</p>
            )}
            <p className={styles.note}>
              {t(
                "Where the relay listens and who gets in is decided on the host, where the installation's root key stays. Signing needs the client's request file.",
              )}
            </p>
            <HostCommands
              commands={[
                [
                  "cxz expose up --listen 0.0.0.0:7349",
                  t("Sets the relay up, or moves it to another address."),
                ],
                [
                  "cxz expose sign --label laptop < laptop.csr > laptop.crt",
                  t("Lets a client in for 30 days."),
                ],
                [
                  "cxz expose revoke SERIAL",
                  t(
                    "Refuses a client's certificate from its next connection on.",
                  ),
                ],
              ]}
            />
            {stopping && (
              <ConfirmationDialog
                title={t("Stop the relay")}
                confirmLabel={t("Stop")}
                failureMessage={error || undefined}
                execute={() =>
                  act(async () => {
                    await changeHost(c, "relay/stop", {}, "POST");
                    return t("Relay stopped.");
                  })
                }
                close={() => setStopping(false)}
              >
                <p>
                  {t(
                    "Every cxz client connected through the relay is disconnected, and none can connect until it is started again. Agents keep running, and certificates stay valid.",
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
