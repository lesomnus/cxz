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
  ValueMenu,
} from "@lesomnus/nox";
import {
  accountAlias,
  type HubAccount,
  type HubAccounts,
} from "#src/shared/api/hub-accounts.ts";
import {
  ACCOUNT_LOGIN,
  SESSION_LOGIN,
} from "#src/features/accounts/account-data.ts";
import { AgentBrand } from "#src/shared/components/agent-brand.tsx";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import { errorText } from "./use-hub-list";
import styles from "./hub.module.css";

/** Adds an account to the hub, or changes what describes one that is there. */
export function AccountEditDialog({
  api,
  account,
  saved,
  failed,
  close,
}: {
  api: HubAccounts;
  account?: HubAccount;
  saved: () => void;
  failed: (error: unknown) => void;
  close: () => void;
}) {
  useLocale();
  const id = useId();
  const dialog = useDialogClose(close);
  const [agent, setAgent] = useState(account?.agent ?? "claude");
  const [login, setLogin] = useState(ACCOUNT_LOGIN);
  const [alias, setAlias] = useState(account?.alias ?? "");
  const [name, setName] = useState(account?.name ?? "");
  const [description, setDescription] = useState(account?.description ?? "");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const title = account ? t("Edit account") : t("Add account");

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (busy) return;
    if (!accountAlias.test(alias)) {
      setError(
        t(
          "Use 1–63 lowercase letters, digits or hyphens, starting with a letter.",
        ),
      );
      return;
    }
    setBusy(true);
    setError("");
    // Without a name an account is called by its alias, as on a node.
    const text = { alias, name: name.trim() || alias, description };
    try {
      await (account
        ? api.edit(account.key, text)
        : api.add(
            agent,
            text,
            agent === "claude" && login === SESSION_LOGIN ? login : undefined,
          ));
      saved();
      dialog.dismiss();
    } catch (error) {
      setError(errorText(error));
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
      dismissible={!busy}
      aria-busy={busy}
    >
      <form onSubmit={submit} noValidate>
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
        </DialogHeader>
        <DialogBody className={styles.dialog}>
          <p>
            {account
              ? t("Every node of yours that has it follows.")
              : t(
                  "Every node of yours gets it. Logging in is done on each node: no login passes through the hub.",
                )}
          </p>
          <Form as="fieldset" columns={1} disabled={busy} aria-label={title}>
            {!account && (
              <FormField label={t("Agent")}>
                <ValueMenu
                  label={t("Agent")}
                  alignItemWithTrigger
                  value={agent}
                  options={(["claude", "codex"] as const).map((value) => ({
                    value,
                    label: value === "claude" ? "Claude" : "Codex",
                    icon: <AgentBrand agent={value} />,
                  }))}
                  choose={setAgent}
                  disabled={busy}
                />
              </FormField>
            )}
            {!account && agent === "claude" && (
              <FormField label={t("Login")}>
                <ValueMenu
                  label={t("Login")}
                  alignItemWithTrigger
                  value={login}
                  options={[
                    { value: ACCOUNT_LOGIN, label: t("Once for the account") },
                    { value: SESSION_LOGIN, label: t("For each session") },
                  ]}
                  choose={setLogin}
                  disabled={busy}
                />
              </FormField>
            )}
            <FormField label={t("Alias")} htmlFor={`${id}-alias`}>
              <input
                id={`${id}-alias`}
                value={alias}
                autoFocus
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
                maxLength={63}
                aria-invalid={
                  (!!error && !accountAlias.test(alias)) || undefined
                }
                onChange={(event) => {
                  setAlias(event.target.value);
                  setError("");
                }}
              />
            </FormField>
            <FormField label={t("Display name")} htmlFor={`${id}-name`}>
              <input
                id={`${id}-name`}
                value={name}
                autoComplete="off"
                maxLength={200}
                placeholder={alias}
                onChange={(event) => setName(event.target.value)}
              />
            </FormField>
            <FormField label={t("Description")} htmlFor={`${id}-description`}>
              <input
                id={`${id}-description`}
                value={description}
                autoComplete="off"
                maxLength={500}
                onChange={(event) => setDescription(event.target.value)}
              />
            </FormField>
          </Form>
          {error && <ErrorNotice error={error} local />}
        </DialogBody>
        <DialogFooter>
          <Button type="submit" loading={busy} disabled={busy || !alias}>
            {account ? t("Save") : t("Add account")}
          </Button>
          <Button type="button" onClick={dialog.dismiss} disabled={busy}>
            {t("Cancel")}
          </Button>
        </DialogFooter>
      </form>
    </Dialog>
  );
}
