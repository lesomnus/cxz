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
import {
  type HubNode,
  HubNodes,
  type HubTokens,
  loginCommand,
  type TokenApproval,
  approvalLink,
} from "#src/shared/api/hub.ts";
import { CopyButton } from "#src/shared/components/copy-button.tsx";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import styles from "./hub.module.css";

const defaultMethods = [
  "/cxz.Hub/Nodes",
  "/cxz.Hub/Updates",
  "/cxz.ConnectionService/List",
  "/cxz.SessionService/*",
  "/cxz.ProjectService/*",
].join("\n");

/** The browser only receives the key once, after the account owner approves. */
export function TokenCreateDialog({
  api,
  origin,
  created,
  failed,
  close,
}: {
  api: Pick<HubTokens, "begin" | "wait">;
  origin: string;
  created: () => void;
  failed: (error: unknown) => void;
  close: () => void;
}) {
  useLocale();
  const id = useId();
  const dialog = useDialogClose(close);
  const [name, setName] = useState("");
  const [days, setDays] = useState("90");
  const [scope, setScope] = useState("");
  const [methods, setMethods] = useState(defaultMethods);
  const [nodes, setNodes] = useState<HubNode[]>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [pending, setPending] = useState<TokenApproval>();
  const [token, setToken] = useState("");
  const request = useRef<AbortController | null>(null);
  useEffect(() => {
    const controller = new AbortController();
    new HubNodes(origin)
      .list(false, controller.signal)
      .then(setNodes)
      .catch((error) => {
        if (!controller.signal.aborted) setError(error.message);
      });
    return () => {
      controller.abort();
      request.current?.abort();
    };
  }, [origin]);

  function cancel() {
    request.current?.abort();
    dialog.dismiss();
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (request.current) return;
    const allow = methods
      .split("\n")
      .map((method) => method.trim())
      .filter(Boolean);
    const count = Number(days);
    const end = new Date(Date.now() + count * 86400000);
    if (!name.trim()) return setError(t("Give the token a name."));
    if (!allow.length) return setError(t("Enter at least one allowed method."));
    if (
      days &&
      (!Number.isInteger(count) ||
        count < 1 ||
        !Number.isFinite(end.getTime()) ||
        end.getUTCFullYear() > 9999)
    )
      return setError(t("Enter a positive number of days or leave it blank."));
    const controller = new AbortController();
    request.current = controller;
    const { signal } = controller;
    setBusy(true);
    setError("");
    try {
      const approval = await api.begin(
        {
          name: name.trim(),
          allow,
          scope,
          date_expired: days ? end.toISOString() : undefined,
        },
        signal,
      );
      if (signal.aborted) return;
      setPending(approval);
      setBusy(false);
      const result = await api.wait(approval, signal);
      if (signal.aborted) return;
      if ("error" in result) {
        setError(
          result.error === "access_denied"
            ? t("The token request was denied.")
            : t("The approval code expired. Request a new code."),
        );
        return;
      }
      setToken(result.token);
      created();
    } catch (error) {
      if (signal.aborted) return;
      setError(error instanceof Error ? error.message : String(error));
      failed(error);
    } finally {
      request.current = null;
      if (!signal.aborted) {
        setBusy(false);
        setPending(undefined);
      }
    }
  }

  return (
    <Dialog
      open={dialog.open}
      onClose={cancel}
      onClosed={dialog.onClosed}
      dismissible={!token}
      aria-busy={busy}
    >
      {token ? (
        <>
          <DialogHeader>
            <DialogTitle>{name.trim()}</DialogTitle>
          </DialogHeader>
          <DialogBody className={styles.dialog}>
            <p>{t("Copy the token now. It is shown once, here.")}</p>
            <div className={styles.command}>
              <code>{token}</code>
              <CopyButton value={token} />
            </div>
            <p>{t("Run this command, then paste the token when prompted.")}</p>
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
          </DialogBody>
          <DialogFooter>
            <Button type="button" onClick={dialog.dismiss}>
              {t("Close")}
            </Button>
          </DialogFooter>
        </>
      ) : pending ? (
        <>
          <DialogHeader>
            <DialogTitle>{t("Waiting for approval")}</DialogTitle>
          </DialogHeader>
          <DialogBody className={styles.dialog}>
            <p role="status">
              {t(
                "Open your roster account and approve this code. Keep this window open to receive your token.",
              )}
            </p>
            <div className={styles.command}>
              <code>{pending.user_code}</code>
              <CopyButton value={pending.user_code} />
            </div>
            <a
              href={approvalLink(pending)}
              target="_blank"
              rel="noopener noreferrer"
              className={styles.detail}
            >
              {pending.verification_uri}
            </a>
          </DialogBody>
          <DialogFooter>
            <Button type="button" onClick={cancel}>
              {t("Cancel")}
            </Button>
          </DialogFooter>
        </>
      ) : (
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
                  onChange={(e) => setName(e.target.value)}
                />
              </FormField>
              <FormField label={t("Node")} htmlFor={`${id}-node`}>
                <select
                  id={`${id}-node`}
                  value={scope}
                  onChange={(e) => setScope(e.target.value)}
                >
                  <option value="">{t("All my nodes")}</option>
                  {nodes?.map((node) => (
                    <option key={node.id} value={`node:${node.id}`}>
                      {node.name}
                    </option>
                  ))}
                </select>
              </FormField>
              <FormField
                label={t("Allowed methods, one per line")}
                htmlFor={`${id}-allow`}
              >
                <textarea
                  id={`${id}-allow`}
                  rows={5}
                  spellCheck={false}
                  value={methods}
                  onChange={(e) => setMethods(e.target.value)}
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
                  placeholder={t("Never")}
                  value={days}
                  onChange={(e) => setDays(e.target.value)}
                />
              </FormField>
            </Form>
            {error && <ErrorNotice error={error} local />}
          </DialogBody>
          <DialogFooter>
            <Button type="submit" loading={busy} disabled={busy}>
              {t("Request approval")}
            </Button>
            <Button type="button" onClick={cancel}>
              {t("Cancel")}
            </Button>
          </DialogFooter>
        </form>
      )}
    </Dialog>
  );
}
