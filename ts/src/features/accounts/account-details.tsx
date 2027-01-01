import { EditableValue } from "#src/shared/components/editable-value.tsx";
import { DateTime, RelativeTime } from "#src/shared/components/date-time.tsx";
import { useLocalError } from "#src/shared/errors/error-context.tsx";
import { useRef, useState } from "react";
import { ConnectError } from "@connectrpc/connect";
import {
  Button,
  Popover,
  SectionGroup,
  Section,
  TableSection,
} from "@lesomnus/nox";
import { ConfirmationDialog } from "#src/shared/components/confirmation-dialog.tsx";
import type { Account } from "#gen/cxz/account_pb";
import type { Session } from "#gen/cxz/session_pb";
import type { Project } from "#gen/cxz/project_pb";
import { AccountAuthStatus_State as AuthState } from "#gen/cxz/account_svc_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import { useRemote } from "#src/shared/api/use-remote.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import { AgentBrand } from "#src/shared/components/agent-brand.tsx";
import {
  ResourceFields,
  ResourceFieldsGroup,
  ResourceIdentityFields,
} from "#src/shared/components/resource-fields.tsx";
import { SessionTable } from "#src/features/session/table/session-table.tsx";
import {
  ResourceDashboard,
  ResourceDashboardColumn,
} from "#src/shared/components/resource-layout.tsx";
import { SessionActionIcon } from "#src/features/session/components/session-action-icon.tsx";
import { UsageReport } from "#src/features/activity/usage-report.tsx";
import {
  ACCOUNT_LOGIN,
  SESSION_LOGIN,
  accountRef,
  changeLogin,
  keepsToken,
  accountStatus,
  editAccount,
  validateAccountField,
  type AccountField,
} from "./account-data";
import { LoginPanel } from "./login-panel";
import { AccountQuotaSquare } from "./account-quota-square";
import { key } from "@lesomnus/payday/store";
import { Id } from "@lesomnus/payday/pdid";
import {
  ACCOUNT_INFO_TTL,
  ACCOUNT_LIST_KEY,
  accountReadPrefix,
} from "#src/shared/api/read-cache.ts";
import styles from "#src/shared/components/resource-surface.module.css";
import accountStyles from "./accounts.module.css";
import actionStyles from "#src/shared/components/resource-action.module.css";
import dashboardStyles from "#src/shared/components/resource-dashboard.module.css";
export function AccountDetails({
  c,
  account,
  sessions,
  projects,
  sessionsLoading,
  erased,
  saved,
  refreshMetadata,
  metadataLoading = false,
}: {
  c: Connection;
  account: Account;
  sessions: Session[];
  projects: Project[];
  sessionsLoading: boolean;
  erased: () => void;
  saved: (account: Account) => void;
  refreshMetadata?: () => Promise<void>;
  metadataLoading?: boolean;
}) {
  const identity = account.id.length ? key(account.id) : account.alias;
  const cachePrefix = accountReadPrefix(identity);
  const [refreshVersion, setRefreshVersion] = useState(0);
  const [usageLoading, setUsageLoading] = useState(false);
  const [quotaLoading, setQuotaLoading] = useState(false);
  const editable = (field: AccountField, label: string) => (
    <div className={accountStyles.editable}>
      <EditableValue
        label={label}
        value={account[field]}
        monospace
        validate={(value) => validateAccountField(field, value)}
        save={async (value) => {
          const updated = await editAccount(c.accounts, account, field, value);
          c.reads.invalidatePrefix(cachePrefix);
          c.store.apply("cxz.Account", [{ key: updated.id, value: updated }]);
          saved(updated);
        }}
      />
    </div>
  );
  const status = useRemote(
    (signal) => accountStatus(c, account.alias, signal),
    [c, identity, account.alias],
    {
      cache: {
        store: c.reads,
        // What was known of one way to log in says nothing of the other.
        key: `${cachePrefix}auth/${account.authBackend}`,
        ttl: ACCOUNT_INFO_TTL,
      },
    },
  );
  function refreshAccount() {
    c.reads.invalidatePrefix(cachePrefix);
    const pending = Promise.all([refreshMetadata?.(), status.reload()]);
    setRefreshVersion((version) => version + 1);
    return pending;
  }
  const [unpinning, setUnpinning] = useState(false);
  const [unpinError, setUnpinError] = useState("");
  async function unpin() {
    setUnpinning(true);
    setUnpinError("");
    try {
      const updated = await editAccount(
        c.accounts,
        account,
        "loginIdentity",
        "",
      );
      c.reads.invalidatePrefix(cachePrefix);
      c.store.apply("cxz.Account", [{ key: updated.id, value: updated }]);
      saved(updated);
    } catch (error) {
      setUnpinError(
        error instanceof ConnectError || error instanceof Error
          ? error.message
          : t("Could not unpin this account."),
      );
    } finally {
      setUnpinning(false);
    }
  }
  const [switching, setSwitching] = useState(false),
    [switchError, setSwitchError] = useState("");
  const [login, setLogin] = useState(false),
    [logout, setLogout] = useState(false),
    [erase, setErase] = useState(false),
    [eraseError, setEraseError] = useState("");
  const didErase = useRef(false);
  const labels = {
    [AuthState.READY]: "Signed in",
    [AuthState.LOGIN_REQUIRED]: "Login required",
    [AuthState.SESSION_SCOPED]: "Session-scoped login",
    [AuthState.BUSY]: "Authentication busy",
    [AuthState.UNSPECIFIED]: "Unknown",
  };
  const sessionScoped = status.data
    ? status.data.scope === "session" ||
      status.data.state === AuthState.SESSION_SCOPED
    : account.authBackend === SESSION_LOGIN;
  const token = keepsToken(account);
  const signedIn = status.data?.state === AuthState.READY;
  const statusError = useLocalError(status.error);
  const statusText = status.loading
    ? "Checking login…"
    : status.data
      ? labels[status.data.state ?? AuthState.UNSPECIFIED]
      : status.error && !statusError
        ? "-"
        : "Status unavailable";
  return (
    <ResourceDashboard className={accountStyles.details}>
      <ResourceDashboardColumn kind="information">
        <Section
          aria-label="Account details"
          className={accountStyles.informationDetails}
        >
          <ResourceFieldsGroup>
            <ResourceIdentityFields
              rows={[
                ["Name", editable("name", "Name"), account.desc],
                ["Alias", editable("alias", "Alias")],
                {
                  label: "Account ID",
                  value:
                    account.id.length === 16
                      ? new Id(account.id).toString()
                      : undefined,
                  identifier: true,
                },
              ]}
            />
            <ResourceFields
              columns={2}
              rows={[
                [
                  "Agent",
                  <span className={accountStyles.agent}>
                    <AgentBrand agent={account.agent} />
                    {account.agent}
                  </span>,
                ],
                [
                  "Authentication backend",
                  <span className={accountStyles.fieldValue}>
                    <span>{account.authBackend || "—"}</span>
                    {account.agent === "claude" && (
                      <Button
                        variant="outline"
                        disabled={account.retired}
                        onClick={() => {
                          setSwitchError("");
                          setSwitching(true);
                        }}
                      >
                        {token
                          ? t("Log in for each session")
                          : t("Log in once for the account")}
                      </Button>
                    )}
                  </span>,
                ],
                ...(account.retired
                  ? [
                      {
                        label: t("Status"),
                        value: (
                          <span className={accountStyles.fieldValue}>
                            {t("Retired")}
                          </span>
                        ),
                        labelDetail: t(
                          "No new session or login can use this account. Its sessions are kept.",
                        ),
                      },
                    ]
                  : []),
                [
                  "Provider account",
                  account.loginIdentity ? (
                    <span className={accountStyles.fieldValue}>
                      <span>{t("Pinned by its first login")}</span>
                      <Button
                        variant="outline"
                        onClick={() => void unpin()}
                        disabled={unpinning}
                      >
                        {t("Unpin")}
                      </Button>
                    </span>
                  ) : (
                    <span className={accountStyles.fieldValue}>
                      {t("Pinned by the next login")}
                    </span>
                  ),
                  undefined,
                  unpinError
                    ? unpinError
                    : account.loginIdentity
                      ? t(
                          "A login that reaches a different provider account is refused. Unpin first to change which account this one uses.",
                        )
                      : t(
                          "Which provider account a login reaches is decided by the provider. The next one is remembered, and later logins have to match it.",
                        ),
                ],
                [
                  "Created",
                  <span className={accountStyles.fieldValue}>
                    <DateTime value={account.dateCreated} />
                  </span>,
                  undefined,
                  <RelativeTime value={account.dateCreated} />,
                ],
                [
                  "Updated",
                  <span className={accountStyles.fieldValue}>
                    <DateTime value={account.dateUpdated} />
                  </span>,
                  undefined,
                  <RelativeTime value={account.dateUpdated} />,
                ],
              ]}
            />
          </ResourceFieldsGroup>
        </Section>
        <TableSection aria-label="Sessions using this account" fillHeight>
          <SessionTable
            c={c}
            sessions={sessions}
            projects={projects}
            accounts={[account]}
            loading={sessionsLoading}
            variant="overview"
            showAccount={false}
            showProject
            showToolbar={false}
            horizontalScrollbar
          />
        </TableSection>
      </ResourceDashboardColumn>
      <ResourceDashboardColumn kind="activity">
        <SectionGroup
          className={`${accountStyles.authenticationGroup} ${dashboardStyles.actions}`}
        >
          <Section
            aria-label="Authentication"
            className={accountStyles.authenticationSection}
          >
            <div className={accountStyles.authenticationRow}>
              {sessionScoped ? (
                <small
                  className={`${styles.muted} ${accountStyles.authenticationDescription}`}
                >
                  {status.data?.message ||
                    "Login belongs to each session. Manage it from that session's details."}
                </small>
              ) : (
                <>
                  <Button
                    className={accountStyles.authenticationAction}
                    disabled={
                      status.loading ||
                      login ||
                      logout ||
                      status.data?.scope !== "account" ||
                      !(signedIn ? status.data.canLogout : status.data.canLogin)
                    }
                    onClick={() =>
                      signedIn ? setLogout(true) : setLogin(true)
                    }
                  >
                    {signedIn ? "Log out" : "Log in"}
                  </Button>
                  {token && signedIn && (
                    <Button
                      className={accountStyles.authenticationAction}
                      disabled={login || logout || !status.data?.canLogin}
                      onClick={() => setLogin(true)}
                    >
                      {t("Replace token")}
                    </Button>
                  )}
                  <span
                    className={accountStyles.authenticationStatus}
                    role={statusError ? "alert" : undefined}
                    aria-description={statusError || undefined}
                  >
                    <Popover
                      content={
                        statusError || status.data?.message || statusText
                      }
                    >
                      {token && signedIn && status.data?.dateAdded ? (
                        <span>
                          {t("Token set, added on")}{" "}
                          <DateTime value={status.data.dateAdded} />
                        </span>
                      ) : (
                        <span>{statusText}</span>
                      )}
                    </Popover>
                  </span>
                </>
              )}
            </div>
            {login && (
              <LoginPanel
                modal
                c={c}
                target={{ account: account.alias, token }}
                complete={() => {
                  setLogin(false);
                  refreshAccount();
                }}
                cancel={() => {
                  setLogin(false);
                  status.reload();
                }}
              />
            )}
          </Section>
          <AccountQuotaSquare
            c={c}
            account={account.alias}
            agent={account.agent}
            sessions={sessions}
            identity={identity}
            refreshVersion={refreshVersion}
            onLoadingChange={setQuotaLoading}
          />
          <Section
            as="button"
            className={`${actionStyles.button} ${actionStyles.danger}`}
            aria-label={`Erase account ${account.name || account.alias}`}
            onClick={() => {
              setEraseError("");
              setErase(true);
            }}
          >
            <SessionActionIcon action="erase" />
          </Section>
          <Section
            as="button"
            className={actionStyles.button}
            aria-label={`Refresh account ${account.name || account.alias}`}
            minLoadingDuration={500}
            loading={
              metadataLoading || status.loading || usageLoading || quotaLoading
            }
            onClick={refreshAccount}
          >
            <SessionActionIcon action="restart" />
          </Section>
        </SectionGroup>
        <UsageReport
          c={c}
          account={account.alias}
          accountId={account.id}
          className={dashboardStyles.usageSection}
          hideRefresh
          refreshVersion={refreshVersion}
          onLoadingChange={setUsageLoading}
        />
      </ResourceDashboardColumn>
      {erase && (
        <ConfirmationDialog
          title={`Erase account · ${account.name || account.alias}`}
          confirmLabel="Erase permanently"
          failureMessage={eraseError || undefined}
          close={() => {
            setErase(false);
            if (didErase.current) {
              didErase.current = false;
              erased();
            }
          }}
          execute={async () => {
            setEraseError("");
            try {
              await c.accounts.erase(
                account.id.length
                  ? { key: { case: "id", value: account.id } }
                  : accountRef(account.alias),
                { timeoutMs: 600000 },
              );
              c.reads.invalidatePrefix(cachePrefix);
              c.reads.invalidate(ACCOUNT_LIST_KEY);
              didErase.current = true;
              return true;
            } catch (error) {
              setEraseError(ConnectError.from(error).rawMessage);
              return false;
            }
          }}
        >
          <p>
            Permanently erase <strong>{account.name || account.alias}</strong> (
            {account.alias}) and all sessions linked to this account.
          </p>
          <p>
            This deletes their conversations, memory, attachments and agent
            profiles, along with this account's saved login, authorizations and
            AI task configuration.
          </p>
          <p>
            Project workspaces and resources shared with other accounts are
            kept. This cannot be undone.
          </p>
        </ConfirmationDialog>
      )}
      {switching && (
        <ConfirmationDialog
          title={
            token
              ? t("Log in for each session")
              : t("Log in once for the account")
          }
          confirmLabel={t("Change login")}
          failureMessage={switchError || undefined}
          close={() => setSwitching(false)}
          execute={async () => {
            setSwitchError("");
            try {
              const updated = await changeLogin(
                c.accounts,
                account,
                token ? SESSION_LOGIN : ACCOUNT_LOGIN,
              );
              c.reads.invalidatePrefix(cachePrefix);
              c.store.apply("cxz.Account", [
                { key: updated.id, value: updated },
              ]);
              saved(updated);
              return true;
            } catch (error) {
              setSwitchError(ConnectError.from(error).rawMessage);
              return false;
            }
          }}
        >
          <p>
            {token
              ? t(
                  "The token kept for this account is removed here, and each session asks for a login of its own when it next starts. Running sessions keep the token until they are restarted, and Anthropic still accepts it.",
                )
              : t(
                  "You save one token made with claude setup-token, and the sessions of this account use it from their next start. The agent in a session can read it, and it stays valid for a year. Prefer a login for each session for repositories you do not trust.",
                )}
          </p>
        </ConfirmationDialog>
      )}
      {logout && (
        <ConfirmationDialog
          title={`Log out · ${account.name || account.alias}`}
          confirmLabel="Log out"
          close={() => setLogout(false)}
          execute={async () => {
            await c.accounts.logout(accountRef(account.alias), {
              timeoutMs: 10000,
            });
            refreshAccount();
            return true;
          }}
        >
          <p>
            Remove this account's saved login and revoke future token supply.
            Running sessions may keep tokens already received.
          </p>
          {token && (
            <p>
              {t(
                "Running sessions keep this token until they are restarted, and Anthropic still accepts it.",
              )}
            </p>
          )}
        </ConfirmationDialog>
      )}
    </ResourceDashboard>
  );
}
