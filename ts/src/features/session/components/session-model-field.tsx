import { useId } from "react";
import { FormField, ValueMenu } from "@lesomnus/nox";
import type { Account } from "#gen/cxz/account_pb";
import type { AccountModel } from "#gen/cxz/account_svc_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import { useAccountModels } from "#src/features/accounts/account-models.ts";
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

/** Why the choices are not the account's own, when nobody is logged in to it. */
export const modelsWithoutLoginNote = (listed: number) =>
  listed
    ? t(
        "What the agent offers. Log in under Settings › Auxiliary AI to see what this account may use.",
      )
    : t(
        "Reading this account's models needs a login under Settings › Auxiliary AI.",
      );

export function SessionModelField({
  c,
  account,
  saved,
  from,
  starting,
  value,
  choose,
  remember,
  setRemember,
  disabled,
}: {
  c: Pick<Connection, "accounts" | "reads">;
  account?: Account;
  /** What a session of the account's agent starts with. */
  saved: string;
  /** Whose choice that is. */
  from: "browser" | "installation";
  /** Whether `saved` is known: the installation may not have answered. */
  starting: "ready" | "loading" | "failed";
  value: string;
  choose: (model: string) => void;
  remember: boolean;
  setRemember: (remember: boolean) => void;
  disabled: boolean;
}) {
  const id = useId();
  const catalog = useAccountModels(c, account);
  const { needsLogin } = catalog;
  const models =
    account && !catalog.loading ? (catalog.data?.models ?? []) : [];
  const note = !account
    ? t("Choose an account to see its models.")
    : catalog.loading || starting === "loading"
      ? t("Loading model choices…")
      : needsLogin
        ? modelsWithoutLoginNote(models.length)
        : catalog.error
          ? t("Model choices are unavailable for this account.")
          : value && !models.some(({ id }) => id === value)
            ? t("This account does not report {model}.", { model: value })
            : starting === "failed"
              ? t("This installation's default model could not be read.")
              : value && value === saved && from === "installation"
                ? t("The default of this installation for new sessions.")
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
          disabled={disabled || !account || starting === "loading"}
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
