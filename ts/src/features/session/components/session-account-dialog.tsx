import { useState } from "react";
import { Button, FormField, ValueMenu } from "@lesomnus/nox";
import { key } from "@lesomnus/payday/store";
import type { Account } from "#gen/cxz/account_pb";
import { AccountAuthStatus_State as AuthState } from "#gen/cxz/account_svc_pb";
import type { Session } from "#gen/cxz/session_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import { useRemote } from "#src/shared/api/use-remote.ts";
import {
  accountOption,
  accountStatus,
  listAccounts,
} from "#src/features/accounts/account-data.ts";
import { ConfirmationDialog } from "#src/shared/components/confirmation-dialog.tsx";
import { AgentBrand } from "#src/shared/components/agent-brand.tsx";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { errorNotificationOptions } from "#src/shared/errors/error-notification.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import { isSessionRunning } from "#src/features/session/model/session-actions.ts";

/** Choose another account of the session's agent and rebind the session to it. */
export function SessionAccountDialog({
  c,
  session,
  account,
  switchAccount,
  openAccount,
  close,
}: {
  c: Pick<Connection, "accounts">;
  session: Session;
  account?: Account;
  switchAccount: (alias: string) => Promise<boolean>;
  openAccount: (alias: string) => void;
  close: () => void;
}) {
  useLocale();
  const accounts = useRemote((signal) => listAccounts(c, signal), [c]);
  const available = (accounts.data ?? []).filter(
    (a) => a.agent === session.agent,
  );
  const bound = account ?? session.account;
  const boundId = key(bound?.id);
  const listed = available.find((a) =>
    boundId ? key(a.id) === boundId : a.alias === bound?.alias,
  );
  const current = listed ?? bound;
  const currentAlias = current?.alias ?? "";
  const choices =
    current?.alias && !listed ? [current, ...available] : available;
  const [selection, select] = useState<string>();
  const alias = selection ?? currentAlias;
  const running = isSessionRunning(session);
  const chosen = !!alias && alias !== currentAlias;
  // Read anew for each choice, never from the account page's cache: it is what
  // a person goes by before work is stopped. The dialog says a failure itself,
  // so that raises no alert for the whole app. The change waits for the answer,
  // and a read that fails or runs out of time is one.
  const status = useRemote(
    (signal) =>
      accountStatus(c, alias, signal, errorNotificationOptions(false)),
    [c, alias],
    { enabled: chosen },
  );
  const [switching, setSwitching] = useState(false);
  const loginRequired =
    !status.loading && status.data?.state === AuthState.LOGIN_REQUIRED;
  function statusText() {
    if (status.loading) return t("Checking login…");
    switch (status.data?.state) {
      case AuthState.READY:
        return t(
          "A login is saved for this account as of now. Whether the provider still accepts it is not checked.",
        );
      case AuthState.LOGIN_REQUIRED:
        return running
          ? t(
              "This account needs a login. If you change now, the running work stops and the session cannot start again until you log in.",
            )
          : t(
              "This account needs a login. The session cannot start with it until you log in.",
            );
      case AuthState.SESSION_SCOPED:
        return t(
          "This account logs in for each session, so whether this session will ask for a login cannot be checked here.",
        );
      default:
        return t(
          "Could not check whether this account is logged in. The session may not start until you log in.",
        );
    }
  }
  return (
    <ConfirmationDialog
      title={t("Change account")}
      confirmLabel={running ? t("Stop and change") : t("Change")}
      close={close}
      failureMessage={t(
        "Could not change the account. Check session status before retrying.",
      )}
      confirmDisabled={!chosen || status.loading}
      execute={async () => {
        setSwitching(true);
        try {
          return await switchAccount(alias);
        } finally {
          setSwitching(false);
        }
      }}
    >
      <p>
        {t(
          "The conversation, its history and its settings stay with this session. The new account may ask you to log in before the session runs again.",
        )}
      </p>
      {running && (
        <p className="muted">
          {t(
            "Any work in progress stops. The session starts again after the account changes.",
          )}
        </p>
      )}
      <FormField label={t("Account")}>
        <ValueMenu
          label={t("Account")}
          reserveDescriptionSpace
          alignItemWithTrigger
          value={alias}
          options={[
            ...(!currentAlias
              ? [{ value: "", label: t("Choose an account") }]
              : []),
            ...choices.map((a) => ({
              ...accountOption(a),
              icon: <AgentBrand agent={a.agent} />,
            })),
          ]}
          choose={select}
        />
      </FormField>
      {accounts.data && !available.some((a) => a.alias !== currentAlias) && (
        <p className="muted">
          {t("No other account is registered for this agent.")}
        </p>
      )}
      {accounts.error && <ErrorNotice error={accounts.error} />}
      {chosen && (
        <>
          <p role="status">{statusText()}</p>
          {status.error && <ErrorNotice local error={status.error} />}
          {loginRequired && (
            <Button
              type="button"
              disabled={switching}
              onClick={() => openAccount(alias)}
            >
              {t("Open account")}
            </Button>
          )}
        </>
      )}
    </ConfirmationDialog>
  );
}
