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
import {
  accessTokenDays,
  type HubTokens,
  loginCommand,
  type MadeAccessToken,
} from "#src/shared/api/hub.ts";
import { CopyButton } from "#src/shared/components/copy-button.tsx";
import { DateTime } from "#src/shared/components/date-time.tsx";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import styles from "./hub.module.css";

/** Makes an access token and shows it, which happens once. */
export function TokenCreateDialog({
  api,
  origin,
  created,
  failed,
  close,
}: {
  api: Pick<HubTokens, "create">;
  origin: string;
  created: () => void;
  failed: (error: unknown) => void;
  close: () => void;
}) {
  useLocale();
  const id = useId();
  const dialog = useDialogClose(close);
  const [name, setName] = useState("");
  const [days, setDays] = useState(String(accessTokenDays.default));
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [made, setMade] = useState<MadeAccessToken>();

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy) return;
    const count = Number(days);
    if (!name.trim()) {
      setError(t("Give the token a name."));
      return;
    }
    if (!Number.isInteger(count) || count < 1 || count > accessTokenDays.most) {
      setError(
        t("Choose from 1 to {most} days.", { most: accessTokenDays.most }),
      );
      return;
    }
    setBusy(true);
    setError("");
    try {
      setMade(await api.create(name.trim(), count));
      created();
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
      // The token is not told again, so a stray click must not lose it.
      dismissible={!busy && !made}
      aria-busy={busy}
    >
      {!made ? (
        <form onSubmit={submit} noValidate>
          <DialogHeader>
            <DialogTitle>{t("New access token")}</DialogTitle>
          </DialogHeader>
          <DialogBody className={styles.dialog}>
            <Form
              as="fieldset"
              columns={1}
              aria-label={t("New access token")}
              disabled={busy}
            >
              <FormField label={t("Name")} htmlFor={`${id}-name`}>
                <input
                  id={`${id}-name`}
                  value={name}
                  autoComplete="off"
                  maxLength={64}
                  placeholder={t("Where it is used, such as my laptop")}
                  autoFocus
                  onChange={(event) => {
                    setName(event.target.value);
                    setError("");
                  }}
                />
              </FormField>
              <FormField
                label={t("Days until it expires")}
                htmlFor={`${id}-days`}
              >
                <input
                  id={`${id}-days`}
                  type="number"
                  min={1}
                  max={accessTokenDays.most}
                  value={days}
                  onChange={(event) => {
                    setDays(event.target.value);
                    setError("");
                  }}
                />
              </FormField>
            </Form>
            {error && <ErrorNotice error={error} local />}
          </DialogBody>
          <DialogFooter>
            <Button type="submit" loading={busy} disabled={busy}>
              {t("Make token")}
            </Button>
            <Button type="button" onClick={dialog.dismiss} disabled={busy}>
              {t("Cancel")}
            </Button>
          </DialogFooter>
        </form>
      ) : (
        <>
          <DialogHeader>
            <DialogTitle>{made.name}</DialogTitle>
          </DialogHeader>
          <DialogBody className={styles.dialog}>
            <p>{t("Copy the token now. It is shown once, here.")}</p>
            <div className={styles.command}>
              <code>{made.token}</code>
              <CopyButton value={made.token} />
            </div>
            <p>{t("Run this where you use it, and paste the token:")}</p>
            <div className={styles.command}>
              <code>{loginCommand(origin)}</code>
              <CopyButton value={loginCommand(origin)} />
            </div>
            {origin.startsWith("https:") && (
              <p className={styles.hint}>
                {t(
                  "If this hub's certificate comes from a private CA, that machine does not know it. Put this before the hub's address:",
                )}{" "}
                <code>--hub-ca-file CA.pem</code>
              </p>
            )}
            <p className={styles.hint}>
              {t("It works until:")}{" "}
              <DateTime value={Date.parse(made.date_expires)} />
            </p>
          </DialogBody>
          <DialogFooter>
            <Button type="button" onClick={dialog.dismiss}>
              {t("Close")}
            </Button>
          </DialogFooter>
        </>
      )}
    </Dialog>
  );
}
