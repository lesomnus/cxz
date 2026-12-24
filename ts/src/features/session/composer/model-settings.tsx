import { Icon } from "#src/shared/icons/icon.tsx";
import { AgentBrand } from "#src/shared/components/agent-brand.tsx";
import styles from "./model-settings.module.css";
import { localeStore, t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import { IconValueMenu } from "@lesomnus/nox";
import type { Account } from "#gen/cxz/account_pb";
import type { Session, SessionEvent } from "#gen/cxz/session_pb";
import { payload } from "#src/features/session/model/journal.ts";
import type { SessionInfo } from "#src/features/session/model/session-info.ts";

type ModelOption = {
  id: string;
  resolved_id?: string;
  name?: string;
  efforts?: string[];
  default_effort?: string;
  default?: boolean;
};
export type ModelCatalog = {
  models: ModelOption[];
  model?: string;
  effort?: string;
  effective_model?: string;
  /** Where the agent read the choices from, as it names it. */
  source?: string;
  /** False when the provider does not confirm which settings are applied. */
  applied_reported?: boolean;
  /** When this catalog was recorded. */
  time?: Date;
};
export function modelCatalog(
  s: Session | undefined,
  events: SessionEvent[],
): ModelCatalog | undefined {
  const event = [...events]
    .reverse()
    .find((e) => e.kind === "models" && e.runId === s?.status?.runId);
  if (!event) return;
  const p = payload(event);
  if (!Array.isArray(p.models)) return;
  return {
    ...p,
    source: typeof p.source === "string" ? p.source : undefined,
    time: event.timeMs > 0n ? new Date(Number(event.timeMs)) : undefined,
    models: p.models.filter(
      (m: ModelOption) => m && typeof m.id === "string" && /^\S+$/.test(m.id),
    ),
  };
}
export function selectedModel(c: ModelCatalog) {
  const applied = c.effective_model || c.model;
  const exact = c.models.find(
    (m) =>
      m.id === c.model &&
      (!applied || m.id === applied || m.resolved_id === applied),
  );
  if (exact) return exact;
  if (applied && applied !== "default")
    return (
      c.models.find((m) => m.id === applied || m.resolved_id === applied) ||
      c.models.find((m) => m.id === c.model && !m.resolved_id)
    );
  return c.models.find((m) => m.default || m.id === "default");
}
// Not a model ID: those have no whitespace.
const refreshValue = "refresh choices";

export function catalogTime(time: Date, now = new Date()) {
  const sameDay = time.toDateString() === now.toDateString();
  return new Intl.DateTimeFormat(localeStore.snapshot().locale, {
    ...(sameDay ? {} : { month: "short", day: "numeric" }),
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  }).format(time);
}

export function ModelSettings({
  session,
  account = session?.account,
  info,
  catalog,
  busy,
  change,
  refresh,
}: {
  session?: Session;
  account?: Account;
  info: SessionInfo;
  catalog?: ModelCatalog;
  busy: boolean;
  change: (kind: "model" | "effort", value: string) => void;
  /** Asks the agent for its choices again; settles once they have arrived. */
  refresh?: () => Promise<void>;
}) {
  useLocale();
  const accountName = account?.name || account?.alias;
  const agent = account?.agent || session?.agent;
  const selected = catalog && selectedModel(catalog);
  const models = catalog?.models.map((m) => m.id) ?? [];
  if (catalog?.models.some((m) => m.default) && !models.includes("default"))
    models.unshift("default");
  const efforts = (selected?.efforts || []).filter(
    (v) => typeof v === "string" && /^\S+$/.test(v),
  );
  if (
    efforts.length &&
    (session?.agent === "claude" || selected?.default_effort)
  )
    efforts.push("default");
  return (
    <div className="model-info">
      <div className={styles.account} role="group" aria-label={t("Account")}>
        <span className={styles.accountLogo}>
          {agent && <AgentBrand agent={agent} />}
        </span>
        <span className="meta-value" title={accountName}>
          {accountName || "—"}
        </span>
      </div>
      {(["model", "effort"] as const).map((kind) => {
        const label = kind === "model" ? t("Model") : t("Effort");
        const values = [...new Set(kind === "model" ? models : efforts)];
        const value =
          (kind === "model" ? catalog?.model : catalog?.effort) || "default";
        const idle = session?.status?.state === "idle";
        const refreshable = kind === "model" && !!refresh;
        const reported = !!values.length || refreshable;
        const disabled = busy || !idle || !reported;
        const options = values.map((value) => ({
          value,
          label: value,
          muted: value === "default",
        }));
        return (
          <IconValueMenu
            key={kind}
            className={`${kind}-field setting-field ${styles.field}`}
            iconClassName={`meta-label ${styles.icon}`}
            icon={
              <Icon
                name={kind === "model" ? "model" : "effort"}
                width="14"
                height="14"
              />
            }
            variant="compact"
            label={label}
            display={info[kind] || "—"}
            value={value}
            {...(refreshable
              ? {
                  // A row of the list, not a menu footer: a fixed region would
                  // push the open menu off its trigger's text.
                  groups: [
                    {
                      label: catalog?.time
                        ? t("Catalog as of {time}", {
                            time: catalogTime(catalog.time),
                          })
                        : t("Provider choices not reported"),
                      items: options,
                    },
                    {
                      label:
                        catalog?.applied_reported === false
                          ? t("Applied value unconfirmed")
                          : undefined,
                      items: [
                        {
                          value: refreshValue,
                          label: t("Refresh choices"),
                          icon: <Icon name="refresh" width="14" height="14" />,
                        },
                      ],
                    },
                  ],
                  awaitAction: true,
                }
              : { options })}
            muted={value === "default"}
            minMenuWidth={kind === "model" ? 180 : 140}
            disabled={disabled}
            disabledReason={
              !reported
                ? t("Provider choices not reported")
                : t("Settings require an idle session")
            }
            choose={(choice) =>
              refreshable && choice === refreshValue
                ? refresh()
                : change(kind, choice)
            }
          />
        );
      })}
    </div>
  );
}
