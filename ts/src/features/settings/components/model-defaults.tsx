import { useState } from "react";
import { Button, Form, FormField, Section, ValueMenu } from "@lesomnus/nox";
import type { Account } from "#gen/cxz/account_pb";
import type { InstallationModelDefaults } from "#gen/cxz/installation_pb";
import { useAccountModels } from "#src/features/accounts/account-models.ts";
import {
  accountOption,
  listAccounts,
} from "#src/features/accounts/account-data.ts";
import { catalogTime } from "#src/features/session/composer/model-settings.tsx";
import { sessionModelOptions } from "#src/features/session/components/session-model-field.tsx";
import type { Connection } from "#src/shared/api/connection.ts";
import {
  ACCOUNT_INFO_TTL,
  ACCOUNT_LIST_KEY,
} from "#src/shared/api/read-cache.ts";
import { useRemote } from "#src/shared/api/use-remote.ts";
import { AgentBrand } from "#src/shared/components/agent-brand.tsx";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { errorNotificationOptions } from "#src/shared/errors/error-notification.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import {
  browserSessionModel,
  defaultModelKey,
  modelAgents,
} from "#src/shared/settings/session-settings.ts";
import { useSettings } from "#src/shared/settings/settings.ts";
import { modelDefault, readModelDefaults, type Answer } from "../installation";
import styles from "./installation-settings.module.css";

const names = { claude: "Claude", codex: "Codex" };

/** The model each agent's new sessions start with on this installation. */
export function ModelDefaults({ c, ready }: { c: Connection; ready: boolean }) {
  const defaults = useRemote((signal) => readModelDefaults(c, signal), [c], {
    enabled: ready,
  });
  // What a save answered is newer than what was read.
  const [saved, setSaved] = useState<{
    read: unknown;
    answer: Answer<InstallationModelDefaults>;
  }>();
  const answer =
    saved && saved.read === defaults.data ? saved.answer : defaults.data;
  const known = answer?.kind === "ready";
  const accounts = useRemote((signal) => listAccounts(c, signal), [c], {
    enabled: known,
    cache: { store: c.reads, key: ACCOUNT_LIST_KEY, ttl: ACCOUNT_INFO_TTL },
  });
  async function save(agent: string, model: string) {
    try {
      const value = await c.installation.saveModelDefault(
        { agent, model },
        { timeoutMs: 10_000, ...errorNotificationOptions(false) },
      );
      setSaved({ read: defaults.data, answer: { kind: "ready", value } });
    } catch (error) {
      // A call that failed may still have been saved.
      void defaults.reload();
      throw error;
    }
  }
  return (
    <Section
      className={styles.section}
      aria-label={t("New sessions")}
      aria-busy={defaults.loading}
    >
      <h2>{t("New sessions")}</h2>
      {answer?.kind === "forbidden" ? (
        <p>
          {t(
            "Only an administrator of this hub can see and control its installation.",
          )}
        </p>
      ) : answer && !known ? (
        <p>
          {t("This installation does not keep default models. Update its cxz.")}
        </p>
      ) : defaults.error ? (
        <>
          <ErrorNotice error={defaults.error} local />
          <div className={styles.actions}>
            <Button onClick={() => void defaults.reload()}>{t("Retry")}</Button>
          </div>
        </>
      ) : (
        <>
          <p className={styles.note}>
            {t(
              "The model a new session starts with, for everyone who uses this installation. Existing sessions keep theirs; change those in their own composer.",
            )}
          </p>
          {accounts.error && <ErrorNotice error={accounts.error} local />}
          {modelAgents.map((agent) => (
            <AgentModelDefault
              key={agent}
              c={c}
              agent={agent}
              accounts={(accounts.data ?? []).filter(
                (account) => account.agent === agent && !account.retired,
              )}
              accountsKnown={!!accounts.data}
              known={known}
              value={modelDefault(answer, agent)}
              save={(model) => save(agent, model)}
            />
          ))}
        </>
      )}
    </Section>
  );
}

function AgentModelDefault({
  c,
  agent,
  accounts,
  accountsKnown,
  known,
  value,
  save,
}: {
  c: Connection;
  agent: (typeof modelAgents)[number];
  accounts: Account[];
  accountsKnown: boolean;
  known: boolean;
  value: string;
  save: (model: string) => Promise<void>;
}) {
  const { store, snapshot } = useSettings();
  const [alias, setAlias] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const account =
    accounts.find((account) => account.alias === alias) ?? accounts[0];
  const catalog = useAccountModels(c, account);
  const models = (account && catalog.data?.models) || [];
  const own = browserSessionModel(snapshot.document, agent);
  const name = names[agent];

  async function run(change: () => Promise<void> | void) {
    setBusy(true);
    setError("");
    try {
      await change();
    } catch (error) {
      setError(String(error));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div
      role="group"
      aria-label={name}
      className={styles.agent}
      data-model-default={agent}
    >
      <Form as="fieldset" columns={1} aria-label={name}>
        <FormField label={t("Default model for {agent}", { agent: name })}>
          <ValueMenu
            label={t("Default model for {agent}", { agent: name })}
            searchable={models.length > 8}
            value={value}
            options={sessionModelOptions(models, value).map((option) => ({
              ...option,
              icon: <AgentBrand agent={agent} />,
            }))}
            choose={(model) => {
              if (model !== value) void run(() => save(model));
            }}
            disabled={!known || busy}
          />
        </FormField>
        {accounts.length > 1 && (
          <FormField label={t("Model list from")}>
            <ValueMenu
              label={t("Model list from")}
              value={account!.alias}
              options={accounts.map(accountOption)}
              choose={setAlias}
              disabled={busy}
            />
          </FormField>
        )}
      </Form>
      <div className={styles.catalog}>
        <small role="status">
          {!account
            ? accountsKnown
              ? t("No {agent} account to read a model list from.", {
                  agent: name,
                })
              : ""
            : catalog.loading
              ? t("Loading model choices…")
              : catalog.error
                ? t("Model choices are unavailable for this account.")
                : catalog.needsLogin
                  ? t(
                      "Reading this account's models needs a login under Settings › Auxiliary AI.",
                    )
                  : catalog.data &&
                    t("Reported for {account} at {time}.", {
                      account: account.name || account.alias,
                      time: catalogTime(catalog.data.readAt),
                    })}
        </small>
        {account && (
          <Button
            loading={catalog.loading}
            disabled={catalog.loading}
            aria-label={t("Refresh the {agent} model list", { agent: name })}
            onClick={() => void catalog.reload()}
          >
            {t("Refresh choices")}
          </Button>
        )}
      </div>
      {own !== undefined && known && (
        <div className={styles.catalog}>
          <small>
            {t("This browser starts with {model} instead.", {
              model: own || t("Provider default"),
            })}
          </small>
          <Button
            onClick={() =>
              void run(() => store.set(defaultModelKey(agent), undefined))
            }
          >
            {t("Use the installation's")}
          </Button>
        </div>
      )}
      {error && <ErrorNotice error={error} local />}
    </div>
  );
}
