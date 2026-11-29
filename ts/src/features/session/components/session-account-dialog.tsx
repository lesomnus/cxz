import { useState } from "react";
import { FormField, ValueMenu } from "@lesomnus/nox";
import { key } from "@lesomnus/payday/store";
import type { Account } from "#gen/cxz/account_pb";
import type { Session } from "#gen/cxz/session_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import { useRemote } from "#src/shared/api/use-remote.ts";
import { listAccounts } from "#src/features/accounts/account-data.ts";
import { ConfirmationDialog } from "#src/shared/components/confirmation-dialog.tsx";
import { AgentBrand } from "#src/shared/components/agent-brand.tsx";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import { isSessionRunning } from "#src/features/session/model/session-actions.ts";

/** Choose another account of the session's agent and rebind the session to it. */
export function SessionAccountDialog({
  c,
  session,
  account,
  switchAccount,
  close,
}: {
  c: Pick<Connection, "accounts">;
  session: Session;
  account?: Account;
  switchAccount: (alias: string) => Promise<boolean>;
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
  return (
    <ConfirmationDialog
      title={t("Change account")}
      confirmLabel={running ? t("Stop and change") : t("Change")}
      close={close}
      failureMessage={t(
        "Could not change the account. Check session status before retrying.",
      )}
      confirmDisabled={!alias || alias === currentAlias}
      execute={() => switchAccount(alias)}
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
              value: a.alias,
              label: a.name || a.alias,
              description: a.alias,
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
    </ConfirmationDialog>
  );
}
