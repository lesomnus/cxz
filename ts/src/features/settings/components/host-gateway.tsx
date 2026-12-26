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
import { DateTime } from "#src/shared/components/date-time.tsx";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import { ResourceFields } from "#src/shared/components/resource-fields.tsx";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { HostCommands } from "./host-commands";
import { HostTopic } from "./host-topic";
import styles from "./installation-settings.module.css";

type Address = { listen: string; origin: string };
type Gateway = {
  config_path?: string;
  origin?: string;
  published?: string;
  tls: boolean;
  tls_proxy?: boolean;
  token_file?: string;
  token_present: boolean;
  certificate_expires?: string;
  certificate_names?: string[];
  state: string;
  needs_refresh: boolean;
  applied?: Address;
  /** What is saved in web.json and differs from what is applied. */
  pending?: string[];
  editable: boolean;
  revision?: string;
  error?: string;
};

const quote = (path: string) => `'${path.replaceAll("'", `'\\''`)}'`;

/** Where this page's own server listens, and how people sign in to it. */
export function HostGateway({
  c,
  access,
}: {
  c: Connection;
  access?: HostAccess;
}) {
  // What web.json was when the dialog opened, so that a change made on the host
  // since then is refused rather than overwritten.
  const [editing, setEditing] = useState<{ revision?: string }>();
  return (
    <HostTopic<Gateway>
      c={c}
      access={access}
      topic="gateway"
      title={t("Web gateway")}
      commands={[]}
    >
      {(gateway, { changes, busy, error, act }) => {
        const saved = {
          listen: gateway.published ?? "",
          origin: gateway.origin ?? "",
        };
        const pending =
          !!gateway.applied &&
          (gateway.applied.listen !== saved.listen ||
            gateway.applied.origin !== saved.origin);
        const others = (gateway.pending ?? []).filter(
          (name) => name !== "listen" && name !== "origin",
        );
        const expires = gateway.certificate_expires;
        return (
          <>
            <ResourceFields
              rows={[
                [t("Browser address"), saved.origin || "—"],
                [t("Listens on"), saved.listen || "—"],
                [
                  t("Encryption"),
                  gateway.tls
                    ? t("By the gateway's certificate")
                    : gateway.tls_proxy
                      ? t("By a proxy in front")
                      : t("None: this machine only"),
                ],
                ...(gateway.tls
                  ? [
                      [
                        t("Certificate for"),
                        gateway.certificate_names?.join(", ") ||
                          t("Cannot be read"),
                      ] as const,
                      [
                        t("Certificate expires"),
                        expires ? (
                          <DateTime value={Date.parse(expires)} />
                        ) : (
                          "—"
                        ),
                      ] as const,
                    ]
                  : []),
                [
                  t("Sign-in token"),
                  gateway.token_present ? t("Present") : t("Missing"),
                ],
                [t("Container"), gateway.state],
              ]}
            />
            {gateway.error && <ErrorNotice error={gateway.error} local />}
            {expires && Date.parse(expires) < Date.now() && (
              <ErrorNotice error={t("The certificate has expired.")} local />
            )}
            {gateway.needs_refresh && (
              <p>
                {t(
                  "The gateway is older than the Manager. Run `cxz web up` on the host.",
                )}
              </p>
            )}
            {pending && (
              <p>
                {t(
                  "Not applied yet: it still serves {origin} on {listen}. Run `cxz web up` on the host, then open the new address and sign in again.",
                  gateway.applied!,
                )}
              </p>
            )}
            {others.length > 0 && (
              <p>
                {t(
                  "Saved in web.json and not applied yet: {names}. Run `cxz web up` on the host to apply it.",
                  { names: others.join(", ") },
                )}
              </p>
            )}
            {changes &&
              (gateway.editable ? (
                <div className={styles.actions}>
                  <Button
                    disabled={busy}
                    onClick={() => setEditing({ revision: gateway.revision })}
                  >
                    {t("Change addresses")}
                  </Button>
                </div>
              ) : (
                <p className={styles.note}>
                  {t(
                    "There is no web.json in this installation's state directory, so its addresses are changed on the host.",
                  )}
                </p>
              ))}
            <p className={styles.note}>
              {t(
                "Applying addresses, and replacing the token or the certificate, is done on the host: it replaces this page's server, and a mistake would lock every browser out.",
              )}
            </p>
            <HostCommands
              commands={[
                ...(gateway.token_file
                  ? ([
                      [
                        `(umask 077; openssl rand -hex 32 > ${quote(gateway.token_file)})`,
                        t(
                          "Makes a new sign-in token. It signs everyone out once `cxz web up` applies it; sign in with the token in that file.",
                        ),
                      ],
                    ] as const)
                  : []),
                [
                  "cxz web up",
                  t(
                    "Applies web.json, a renewed certificate and a new token. Everyone signs in again; agents keep running.",
                  ),
                ],
              ]}
            />
            {editing && (
              <AddressDialog
                saved={saved}
                failure={error}
                save={(address) =>
                  act(async () => {
                    await changeHost(c, "gateway", {
                      ...address,
                      ...editing,
                    });
                    return t(
                      "Saved in web.json. Run `cxz web up` on the host to apply it.",
                    );
                  })
                }
                close={() => setEditing(undefined)}
              />
            )}
          </>
        );
      }}
    </HostTopic>
  );
}

function AddressDialog({
  saved,
  failure,
  save,
  close,
}: {
  saved: Address;
  failure: string;
  save: (address: Address) => Promise<boolean>;
  close: () => void;
}) {
  const id = useId();
  const dialog = useDialogClose(close);
  const [listen, setListen] = useState(saved.listen);
  const [origin, setOrigin] = useState(saved.origin);
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    setFailed(false);
    const done = await save({ listen: listen.trim(), origin: origin.trim() });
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
          <DialogTitle>{t("Change addresses")}</DialogTitle>
        </DialogHeader>
        <DialogBody className={styles.dialog}>
          <Form
            as="fieldset"
            columns={1}
            aria-label={t("Change addresses")}
            disabled={busy}
          >
            <FormField label={t("Browser address")} htmlFor={`${id}-origin`}>
              <input
                id={`${id}-origin`}
                value={origin}
                autoComplete="off"
                autoFocus
                placeholder="https://cxz.example:7350"
                onChange={(event) => setOrigin(event.target.value)}
              />
            </FormField>
            <FormField label={t("Listens on")} htmlFor={`${id}-listen`}>
              <input
                id={`${id}-listen`}
                value={listen}
                autoComplete="off"
                placeholder="127.0.0.1:7350"
                onChange={(event) => setListen(event.target.value)}
              />
            </FormField>
          </Form>
          <p>
            {t(
              "Nothing changes until `cxz web up` runs on the host. After that, this page's address stops working: open the new one and sign in again. Agents keep running.",
            )}
          </p>
          <p className={styles.note}>
            {t(
              "Listening on 0.0.0.0 or a network address lets other machines reach this gateway, and needs an https address with a certificate.",
            )}
          </p>
          {failed && <ErrorNotice error={failure} local />}
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={busy} disabled={busy}>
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
