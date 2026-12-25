import { useState } from "react";
import {
  Button,
  Dialog,
  DialogBody,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@lesomnus/nox";
import type {
  AccountAtNode,
  AccountHost,
  HubAccount,
  HubAccounts,
} from "#src/shared/api/hub-accounts.ts";
import { useDialogClose } from "#src/shared/components/dialog-close.ts";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import { errorText } from "./use-hub-list";
import styles from "./hub.module.css";

type Choice = "hub" | "node" | "exclude" | "include";

/** One account at one node: whether it is used there, and whose version stays. */
export function AccountNodeDialog({
  api,
  account,
  host,
  at,
  saved,
  failed,
  close,
}: {
  api: HubAccounts;
  account: HubAccount;
  host: AccountHost;
  at: AccountAtNode;
  saved: () => void;
  failed: (error: unknown) => void;
  close: () => void;
}) {
  useLocale();
  const dialog = useDialogClose(close);
  const [busy, setBusy] = useState<Choice>();
  const [error, setError] = useState("");
  const names = { name: account.alias, node: host.name };
  async function decide(choice: Choice) {
    if (busy) return;
    setBusy(choice);
    setError("");
    try {
      await (choice === "hub" || choice === "node"
        ? api.resolve(account.key, host.id, choice)
        : api.exclude(account.key, host.id, choice === "exclude"));
      saved();
      dialog.dismiss();
    } catch (error) {
      setError(errorText(error));
      failed(error);
    } finally {
      setBusy(undefined);
    }
  }
  const button = (choice: Choice, label: string) => (
    <Button
      type="button"
      loading={busy === choice}
      disabled={!!busy}
      onClick={() => void decide(choice)}
    >
      {label}
    </Button>
  );
  const conflict = at.status === "conflict";
  const kept = at.status === "kept";
  // What was changed there has to be decided first: until then the hub does not
  // touch it. Retired there already, saying the same here is a decision too.
  const undecided =
    kept || (conflict && at.reason !== "alias" && !at.held?.retired);
  return (
    <Dialog
      open={dialog.open}
      onClose={dialog.dismiss}
      onClosed={dialog.onClosed}
      dismissible={!busy}
      aria-busy={!!busy}
    >
      <DialogHeader>
        <DialogTitle>{t("{name} on {node}", names)}</DialogTitle>
      </DialogHeader>
      <DialogBody className={styles.dialog}>
        <p>{explain(account, at, names)}</p>
        {conflict && at.held && at.reason === "changed" && (
          <p className={styles.hint}>
            {t("On the node: {alias} · {name}", {
              alias: at.held.alias,
              name: at.held.name,
            })}
            {at.held.retired && ` · ${t("retired")}`}
            {at.held.pinned && ` · ${t("bound to a provider account")}`}
          </p>
        )}
        {at.error && <p className={styles.hint}>{at.error}</p>}
        {error && <ErrorNotice error={error} local />}
      </DialogBody>
      <DialogFooter>
        {conflict && button("node", t("Keep the node's"))}
        {(kept || (conflict && at.reason === "changed")) &&
          button(
            "hub",
            account.erased ? t("Retire it there") : t("Use the hub's version"),
          )}
        {!account.erased &&
          (at.excluded
            ? button("include", t("Use it on this node"))
            : !undecided && button("exclude", t("Do not use it on this node")))}
        <Button type="button" onClick={dialog.dismiss} disabled={!!busy}>
          {t("Cancel")}
        </Button>
      </DialogFooter>
    </Dialog>
  );
}

function explain(
  account: HubAccount,
  at: AccountAtNode,
  names: { name: string; node: string },
) {
  if (at.status === "kept")
    return t(
      "{node} goes its own way with the account {name}, and the hub leaves it alone.",
      names,
    );
  if (at.status === "conflict") {
    if (at.reason === "alias")
      return t(
        "Another account on {node} is called {name}, and the hub does not rename it. Rename either of them, or do not use this one there.",
        names,
      );
    if (at.reason === "kind")
      return t(
        "{node} has another agent's account under the same profile key as {name}. The two cannot be one account.",
        names,
      );
    if (account.erased)
      return t(
        "{name} was removed from the hub, but the account was changed on {node}, so it is still in use there.",
        names,
      );
    return t(
      "The account {name} is not as the hub gave it to {node}, so it was not replaced. If it is bound to another provider account there, using the hub's version means logging in again.",
      names,
    );
  }
  if (account.erased)
    return t(
      "{name} was removed from the hub. On {node} it is retired once the node knows: its sessions stay, and nothing new can use it.",
      names,
    );
  return at.excluded
    ? t(
        "{name} is not to be used on {node}. If the node has it, it is retired there, with its sessions kept.",
        names,
      )
    : t(
        "Not using {name} on {node} retires it there. Its sessions stay, nothing new can use it, and other nodes are not affected.",
        names,
      );
}
