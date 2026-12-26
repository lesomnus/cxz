import type { Connection } from "#src/shared/api/connection.ts";
import type { HostAccess } from "#src/shared/api/host.ts";
import { DateTime } from "#src/shared/components/date-time.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { HostCommands } from "./host-commands";
import { HostItem, HostTopic } from "./host-topic";
import styles from "./installation-settings.module.css";

type Audit = {
  entries: {
    time: string;
    at: string;
    who: string;
    from: string;
    method: string;
    path: string;
    status: number;
    what?: string;
  }[];
};

/** Who asked for a change of this host from a browser, and what came of it. */
export function HostAudit({
  c,
  access,
}: {
  c: Connection;
  access?: HostAccess;
}) {
  // An older helper keeps none, and one that does not run tells none. The other
  // sections say so.
  if (access?.host !== "ready" || !access.topics.includes("audit")) return null;
  return (
    <HostTopic<Audit>
      c={c}
      access={access}
      topic="audit"
      title={t("Record of changes")}
      commands={[]}
    >
      {({ entries }) => (
        <>
          {entries.length ? (
            <ul className={styles.items} aria-label={t("Record of changes")}>
              {[...entries].reverse().map((entry, i) => (
                <HostItem
                  key={i}
                  name={entry.what || `${entry.method} ${entry.path}`}
                  details={
                    <>
                      <DateTime value={Date.parse(entry.time)} />
                      {` · ${entry.who} · ${entry.from}`}
                      {entry.at !== "this installation" && ` · ${entry.at}`}
                      {entry.status >= 400 &&
                        ` · ${
                          entry.what
                            ? t("Failed ({status})", entry)
                            : t("Refused ({status})", entry)
                        }`}
                    </>
                  }
                />
              ))}
            </ul>
          ) : (
            <p>{t("No change was asked for yet.")}</p>
          )}
          <HostCommands
            commands={[
              [
                "cxz web audit --tail 500",
                t(
                  "Shows more of them. They stay when the gateway is replaced.",
                ),
              ],
            ]}
          />
        </>
      )}
    </HostTopic>
  );
}
