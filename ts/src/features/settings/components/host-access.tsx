import { Button, Section } from "@lesomnus/nox";
import type { HostAccess } from "#src/shared/api/host.ts";
import { ResourceFields } from "#src/shared/components/resource-fields.tsx";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { HostCommands } from "./host-commands";
import styles from "./installation-settings.module.css";

const helper = "cxz web config-editor";

/** Whether this page may change the host's settings, and how to let it. */
export function HostAccessSection({
  access,
  known,
  error,
  retry,
}: {
  /** Undefined is a gateway without such settings, once it is known. */
  access?: HostAccess;
  known: boolean;
  error?: string;
  retry: () => void;
}) {
  return (
    <Section
      className={styles.section}
      aria-label={t("Changes from the web")}
      aria-busy={!known && !error}
    >
      <h2>{t("Changes from the web")}</h2>
      {error ? (
        <ErrorNotice error={error} local />
      ) : known && !access ? (
        <p>
          {t(
            "This connection's gateway is older than host settings in the web. Update cxz on its host.",
          )}
        </p>
      ) : (
        <>
          <ResourceFields
            rows={[
              [
                t("Changing host settings"),
                access ? (access.changes ? t("Allowed") : t("Off")) : "…",
              ],
              [
                t("Host helper"),
                !access
                  ? "…"
                  : access.host === "ready"
                    ? t("Running")
                    : access.host === "outdated"
                      ? t("Older version")
                      : t("Not running"),
              ],
            ]}
          />
          {access && !access.changes && (
            <>
              <p className={styles.note}>
                {t(
                  'Host settings are read-only here. To change them from the web, add "host_changes": true to web.json on the installation\'s host and run the command below. A browser session is easier to steal than a shell on the host, so this is off by default.',
                )}
              </p>
              <HostCommands
                commands={[
                  [
                    "cxz web up",
                    t(
                      "Applies web.json and replaces this page's server. Everyone signs in again; agents keep running.",
                    ),
                  ],
                ]}
              />
            </>
          )}
          {access && access.host !== "ready" && (
            <>
              <p className={styles.note}>
                {access.host === "outdated"
                  ? t(
                      "The helper on the host is older than this page. Update cxz there and start it again.",
                    )
                  : t(
                      "The gateway has no access to its host's files. Keep this running there to see and change host settings.",
                    )}
              </p>
              <HostCommands
                commands={[
                  [helper, t("Serves this host's settings to the gateway.")],
                ]}
              />
            </>
          )}
          <p className={styles.note}>
            {t(
              "Every change is written to the gateway's log. Switching the version, logins, keys, certificates and uninstalling stay on the host.",
            )}
          </p>
        </>
      )}
      {(error || (access && access.host !== "ready")) && (
        <div className={styles.actions}>
          <Button onClick={retry}>{t("Check again")}</Button>
        </div>
      )}
    </Section>
  );
}
