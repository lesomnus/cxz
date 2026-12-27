import { useCallback, useMemo, useState } from "react";
import { ActionMenu, Button, TableCell, TableRow } from "@lesomnus/nox";
import { HubError } from "#src/shared/api/hub.ts";
import {
  type AccountAtNode,
  type AccountHost,
  type HubAccount,
  type HubAccountList,
  HubAccounts,
} from "#src/shared/api/hub-accounts.ts";
import { ConfirmationDialog } from "#src/shared/components/confirmation-dialog.tsx";
import resourceTableStyles from "#src/shared/components/resource-table.module.css";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { Icon } from "#src/shared/icons/icon.tsx";
import { AccountEditDialog } from "./account-edit-dialog";
import { AccountNodeDialog } from "./account-node-dialog";
import { HubItemName, HubTable, nodeStatusText } from "./hub-table";
import { errorText, useHubList } from "./use-hub-list";
import {
  loadState,
  useReservedHeight,
} from "#src/features/settings/use-reserved-height.ts";
import styles from "./hub.module.css";

const moving = (list: HubAccountList | null) =>
  !!list?.accounts.some((account) =>
    account.nodes.some(({ status }) => status === "pending"),
  );

/** The accounts the hub keeps for a person, and how each node stands with them. */
export function AccountsSection() {
  const api = useMemo(() => new HubAccounts(location.origin), []);
  const ask = useCallback((signal: AbortSignal) => api.list(signal), [api]);
  const { list, error, reload, failed, busy, act, actionError } = useHubList(
    ask,
    moving,
  );
  const [editing, setEditing] = useState<{ account?: HubAccount }>();
  const [removing, setRemoving] = useState<HubAccount>();
  const [removeError, setRemoveError] = useState("");
  const [deciding, setDeciding] = useState<{
    account: HubAccount;
    host: AccountHost;
    at: AccountAtNode;
  }>();
  const hosts = new Map(list?.nodes.map((node) => [node.id, node]));
  const local = (list?.nodes ?? []).flatMap((host) =>
    host.local.map((account) => ({ host, account })),
  );

  const actions = (account: HubAccount) => [
    {
      label: t("Edit"),
      icon: <Icon name="rename" aria-hidden="true" />,
      run: () => setEditing({ account }),
    },
    ...(account.pinned
      ? [
          {
            label: t("Unpin provider account"),
            icon: <Icon name="undo" aria-hidden="true" />,
            run: () =>
              void act(`unpin:${account.key}`, () =>
                api.edit(account.key, { unpin: true }),
              ),
          },
        ]
      : []),
    account.erased
      ? {
          label: t("Restore"),
          icon: <Icon name="refresh" aria-hidden="true" />,
          run: () =>
            void act(`restore:${account.key}`, () => api.restore(account.key)),
        }
      : {
          label: t("Remove"),
          icon: <Icon name="remove" aria-hidden="true" />,
          danger: true,
          run: () => {
            setRemoveError("");
            setRemoving(account);
          },
        },
  ];

  const element = useReservedHeight<HTMLElement>(
    "hub-accounts",
    loadState(!!list, error),
  );
  if (list === null) return null;
  return (
    <section
      ref={element}
      className={styles.section}
      aria-labelledby="hub-accounts-title"
    >
      <header className={styles.heading}>
        <div>
          <h2 id="hub-accounts-title">{t("Your accounts")}</h2>
          <p>
            {t(
              "Kept at this hub and the same on every node of yours. Logins are not: each node is logged in for itself.",
            )}
          </p>
        </div>
        <Button type="button" onClick={() => setEditing({})}>
          {t("Add account")}
        </Button>
      </header>
      {error && <ErrorNotice error={error} local />}
      {actionError && <ErrorNotice error={actionError} local />}
      {!list ? (
        !error && (
          <small className={styles.empty} role="status">
            {t("Loading…")}
          </small>
        )
      ) : !list.accounts.length ? (
        <small className={styles.empty}>{t("No accounts yet.")}</small>
      ) : (
        <HubTable
          label={t("Your accounts")}
          columns={[t("Name"), t("Agent"), t("Nodes")]}
        >
          {list.accounts.map((account) => (
            <TableRow key={account.key} aria-busy={busy.endsWith(account.key)}>
              <HubItemName
                name={account.alias}
                detail={
                  account.erased
                    ? t("removed from the hub")
                    : [account.name, account.description]
                        .filter(Boolean)
                        .join(" · ")
                }
              />
              <TableCell>{account.agent}</TableCell>
              <TableCell>
                <AccountNodes
                  account={account}
                  hosts={hosts}
                  open={(host, at) => setDeciding({ account, host, at })}
                />
              </TableCell>
              <TableCell className={resourceTableStyles.rowActionCell}>
                <ActionMenu
                  label={t("Controls for {name}", { name: account.alias })}
                  triggerClassName={resourceTableStyles.rowActionTrigger}
                  motion={{ from: "top-right", effect: "reveal" }}
                  items={actions(account)}
                />
              </TableCell>
            </TableRow>
          ))}
        </HubTable>
      )}
      {list?.nodes
        .filter((host) => host.needs_update)
        .map((host) => (
          <small key={host.id} className={styles.empty}>
            {t(
              "{name} runs a cxz too old for accounts of the hub. Update it there, and they follow.",
              { name: host.name },
            )}
          </small>
        ))}
      {!!local.length && (
        <>
          <header className={styles.heading}>
            <div>
              <h2>{t("Accounts on one node only")}</h2>
              <p>
                {t(
                  "The hub leaves these alone. Keeping one at the hub changes nothing about it there, and gives your other nodes the same account.",
                )}
              </p>
            </div>
          </header>
          <HubTable
            label={t("Accounts on one node only")}
            columns={[t("Name"), t("Agent"), t("Node")]}
          >
            {local.map(({ host, account }) => (
              <TableRow key={`${host.id}/${account.key}`}>
                <HubItemName
                  name={account.alias}
                  detail={
                    account.retired
                      ? `${account.name} · ${t("retired")}`
                      : account.name
                  }
                />
                <TableCell>{account.agent}</TableCell>
                <TableCell>{host.name}</TableCell>
                <TableCell className={resourceTableStyles.rowActionCell}>
                  <ActionMenu
                    label={t("Controls for {name}", { name: account.alias })}
                    triggerClassName={resourceTableStyles.rowActionTrigger}
                    motion={{ from: "top-right", effect: "reveal" }}
                    items={[
                      {
                        label: t("Keep at the hub"),
                        icon: <Icon name="upload" aria-hidden="true" />,
                        run: () =>
                          void act(`adopt:${account.key}`, () =>
                            api.adopt(account.key, host.id),
                          ),
                      },
                    ]}
                  />
                </TableCell>
              </TableRow>
            ))}
          </HubTable>
        </>
      )}
      {editing && (
        <AccountEditDialog
          api={api}
          account={editing.account}
          saved={reload}
          failed={failed}
          close={() => setEditing(undefined)}
        />
      )}
      {deciding && (
        <AccountNodeDialog
          {...deciding}
          api={api}
          saved={reload}
          failed={failed}
          close={() => setDeciding(undefined)}
        />
      )}
      {removing && (
        <ConfirmationDialog
          title={t("Remove account")}
          confirmLabel={t("Remove")}
          failureMessage={removeError || undefined}
          execute={async () => {
            try {
              await api.remove(removing.key);
            } catch (error) {
              // Removed elsewhere first, which is what was asked for.
              if (!(error instanceof HubError && error.status === 404)) {
                setRemoveError(errorText(error));
                failed(error);
                return false;
              }
            }
            reload();
            return true;
          }}
          close={() => setRemoving(undefined)}
        >
          {t(
            "Remove {name}? It is retired on every node of yours: nothing new can use it, while its sessions and logins there stay. You can restore it. A node where it was changed keeps using it.",
            { name: removing.alias },
          )}
        </ConfirmationDialog>
      )}
    </section>
  );
}

function AccountNodes({
  account,
  hosts,
  open,
}: {
  account: HubAccount;
  hosts: ReadonlyMap<string, AccountHost>;
  open: (host: AccountHost, at: AccountAtNode) => void;
}) {
  if (!account.nodes.length) return "—";
  return (
    <ul className={styles.itemNodes}>
      {account.nodes.map((at) => {
        const host = hosts.get(at.node);
        if (!host) return null;
        return (
          <li key={at.node}>
            <Button
              type="button"
              className={styles.name}
              onClick={() => open(host, at)}
            >
              {`${host.name}: ${accountStatusText(at)}`}
            </Button>
            {at.error && <span className={styles.hint}>{at.error}</span>}
          </li>
        );
      })}
    </ul>
  );
}

/** How a node stands with an account: its login, once nothing else is the matter. */
function accountStatusText({ status, reason, login }: AccountAtNode) {
  if (status === "conflict" && reason === "alias")
    return t("its alias is taken there");
  if (status === "conflict" && reason === "kind")
    return t("another agent's account there");
  if (status === "excluded") return t("not used there");
  if (status === "retired") return t("retired");
  if (status !== "synced") return nodeStatusText(status);
  switch (login) {
    case "ready":
      return t("logged in");
    case "login_required":
      return t("needs a login there");
    case "session_scoped":
      return t("each session logs in");
    case "busy":
      return t("login in progress");
    default:
      return t("synced");
  }
}
