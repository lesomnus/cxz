import { Code, ConnectError, type CallOptions } from "@connectrpc/connect";
import type { Connection } from "#src/shared/api/connection.ts";
import type { Account } from "#gen/cxz/account_pb";
import type { Session } from "#gen/cxz/session_pb";
import { t } from "#src/shared/i18n/i18n.ts";

/** One login for the account, which its sessions are given. */
export const ACCOUNT_LOGIN = "brokered-access-token";
/** A login for each session. */
export const SESSION_LOGIN = "project-local-oauth";

/** Whether an account keeps a token made with `claude setup-token`. */
export const keepsToken = (
  account?: Pick<Account, "agent" | "authBackend"> | null,
) => account?.agent === "claude" && account.authBackend === ACCOUNT_LOGIN;

/** Changes how a Claude account logs in. */
export async function changeLogin(
  client: Pick<Connection["accounts"], "patch">,
  account: Account,
  authBackend: string,
) {
  if (!account.dateUpdated)
    throw new Error("Account version is unavailable. Refresh and try again.");
  const updated = await client.patch(
    {
      ref: { key: { case: "id", value: account.id } },
      dateUpdated: account.dateUpdated,
      authBackend,
    },
    { signal: AbortSignal.timeout(20_000) },
  );
  if (updated.authBackend !== authBackend)
    throw new Error(t("The Manager did not change the account. Update it."));
  return updated;
}

export type AccountField = "name" | "alias" | "loginIdentity";
export function validateAccountField(field: AccountField, value: string) {
  // Only clearing it is a person's to do: the pin is written by the login that
  // reached a provider account, and setting it by hand would say an account was
  // reached that was not.
  if (field === "loginIdentity") {
    if (value !== "")
      return t("A provider account can only be unpinned, not chosen by hand.");
  } else if (field === "name") {
    if (
      !value.trim() ||
      new TextEncoder().encode(value).length > 200 ||
      /[\r\n\t\0]/.test(value)
    )
      return t(
        "Display name must be nonempty, at most 200 bytes and contain no control whitespace.",
      );
  } else if (!/^[a-z][a-z0-9-]{0,62}$/.test(value)) {
    return "Account alias must be 1–63 lowercase letters, digits or hyphens, starting with a letter.";
  }
}

export async function editAccount(
  client: Pick<Connection["accounts"], "get" | "patch">,
  account: Account,
  field: AccountField,
  value: string,
) {
  const invalid = validateAccountField(field, value);
  if (invalid) throw new Error(invalid);
  const ref = account.id.length
    ? { key: { case: "id" as const, value: account.id } }
    : accountRef(account.alias);
  const options = { signal: AbortSignal.timeout(20_000) };
  const current = account.dateUpdated
    ? account
    : await client.get({ ref, select: { all: true } }, options);
  if (!current.dateUpdated)
    throw new Error("Account version is unavailable. Refresh and try again.");
  return client.patch(
    { ref, dateUpdated: current.dateUpdated, [field]: value },
    options,
  );
}

export function sessionsForAccount(
  account: Pick<Account, "id" | "alias">,
  sessions: Session[],
) {
  return sessions.filter((session) => {
    const linked = session.account;
    if (!linked) return false;
    if (account.id.length && linked.id.length)
      return (
        account.id.length === linked.id.length &&
        account.id.every((value, index) => value === linked.id[index])
      );
    return !!linked.alias && linked.alias === account.alias;
  });
}
/** What a menu says of an account. A retired one is listed but not offered. */
export const accountOption = (account: Account) => ({
  value: account.alias,
  label: account.name || account.alias,
  description: account.retired
    ? `${account.alias} · ${t("Retired")}`
    : account.alias,
  disabled: account.retired,
});
export const accountRef = (alias: string) => ({
  key: { case: "alias" as const, value: alias },
});
export async function listAccounts(
  c: Pick<Connection, "accounts">,
  signal?: AbortSignal,
) {
  const items = [];
  let after = "";
  do {
    const page = await c.accounts.list(
      { size: 200, after },
      { signal, timeoutMs: 10000 },
    );
    items.push(...page.items);
    if (page.next && page.next === after)
      throw new Error("Account cursor did not advance.");
    after = page.next;
  } while (after);
  return items;
}
export async function accountStatus(
  c: Pick<Connection, "accounts">,
  alias: string,
  signal: AbortSignal,
  options?: CallOptions,
) {
  try {
    return await c.accounts.status(accountRef(alias), {
      signal,
      timeoutMs: 10000,
      ...options,
    });
  } catch (error) {
    if (ConnectError.from(error).code === Code.Unimplemented)
      throw new ConnectError(
        "Login status unavailable. Update the Manager.",
        Code.Unimplemented,
        undefined,
        undefined,
        error,
      );
    throw error;
  }
}
