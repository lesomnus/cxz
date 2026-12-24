import { useEffect, useId } from "react";
import { FormField, ValueMenu } from "@lesomnus/nox";
import { key } from "@lesomnus/payday/store";
import type { Account } from "#gen/cxz/account_pb";
import type { AccountModel } from "#gen/cxz/account_svc_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import { ACCOUNT_INFO_TTL } from "#src/shared/api/read-cache.ts";
import { useRemote } from "#src/shared/api/use-remote.ts";
import { accountRef } from "#src/features/accounts/account-data.ts";
import { Checkbox } from "#src/shared/components/checkbox.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import styles from "./session-model-field.module.css";

/**
 * The provider's choices, with its default first. A catalog may name that
 * default as a model of its own; choosing nothing already means it. A saved
 * model stays a choice when the account does not report it: a catalog can be
 * unavailable, and an alias need not be listed.
 */
export function sessionModelOptions(
  models: Pick<AccountModel, "id" | "name">[],
  saved: string,
) {
  const listed = models.filter(({ id }) => id && id !== "default");
  return [
    { value: "", label: t("Provider default"), muted: true },
    ...(saved && !listed.some(({ id }) => id === saved)
      ? [{ value: saved, label: saved }]
      : []),
    ...listed.map(({ id, name }) => ({
      value: id,
      label: name || id,
      searchText: id,
    })),
  ];
}

export function SessionModelField({
  c,
  account,
  saved,
  value,
  choose,
  remember,
  setRemember,
  disabled,
}: {
  c: Pick<Connection, "accounts" | "reads">;
  account?: Account;
  /** This browser's default for the account's agent. */
  saved: string;
  value: string;
  choose: (model: string) => void;
  remember: boolean;
  setRemember: (remember: boolean) => void;
  disabled: boolean;
}) {
  const id = useId();
  const cacheKey = `account-models/${key(account?.id)}/${account?.alias ?? ""}`;
  const catalog = useRemote(
    (signal) =>
      c.accounts.models(accountRef(account!.alias), {
        signal,
        timeoutMs: 20000,
      }),
    [c, account?.alias],
    {
      enabled: !!account,
      cache: { store: c.reads, key: cacheKey, ttl: ACCOUNT_INFO_TTL },
    },
  );
  const needsLogin = !!account && !!catalog.data?.needsLogin;
  // A login elsewhere answers this; do not keep asking for one it already has.
  useEffect(() => {
    if (needsLogin) c.reads.invalidate(cacheKey);
  }, [c, cacheKey, needsLogin]);
  const models =
    account && !catalog.loading ? (catalog.data?.models ?? []) : [];
  const note = !account
    ? t("Choose an account to see its models.")
    : catalog.loading
      ? t("Loading model choices…")
      : needsLogin
        ? t(
            "Reading this account's models needs a login under Settings › Auxiliary AI.",
          )
        : catalog.error
          ? t("Model choices are unavailable for this account.")
          : value && !models.some(({ id }) => id === value)
            ? t("This account does not report {model}.", { model: value })
            : t("For this session. The composer can change it later.");
  return (
    <>
      <FormField label={t("Model")}>
        <ValueMenu
          label={t("Model")}
          searchable={models.length > 8}
          value={value}
          options={sessionModelOptions(models, saved)}
          choose={choose}
          disabled={disabled || !account}
        />
      </FormField>
      <small className={`muted ${styles.note}`} role="status">
        {note}
      </small>
      <div className={styles.remember}>
        <Checkbox
          id={id}
          checked={remember && value !== saved}
          disabled={disabled || !account || value === saved}
          onChange={(event) => setRemember(event.target.checked)}
        />
        <label htmlFor={id}>
          {t("Default for this agent in this browser")}
        </label>
      </div>
    </>
  );
}
