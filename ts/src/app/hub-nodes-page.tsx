import { useState } from "react";
import { Button, Section } from "@lesomnus/nox";
import type { HubUser } from "#src/shared/api/hub.ts";
import { AccountsSection } from "#src/features/hub/accounts-section.tsx";
import { NodesSection } from "#src/features/hub/nodes-section.tsx";
import { SkillsSection } from "#src/features/hub/skills-section.tsx";
import { TokensSection } from "#src/features/hub/tokens-section.tsx";
import { UpdatesSection } from "#src/features/hub/updates-section.tsx";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import { RouteLink } from "#src/shared/navigation/route-link.tsx";
import { HubUserLabel } from "#src/features/hub/hub-user-label.tsx";
import styles from "./hub-nodes-page.module.css";

/**
 * A person's nodes without a workspace around them: they have none yet, or none
 * that answers. The workspace needs a connection, and managing nodes does not.
 */
export function HubNodesPage({
  user,
  empty,
  logout,
  hold,
}: {
  user: HubUser;
  empty: boolean;
  logout: () => Promise<void>;
  hold: (held: boolean) => void;
}) {
  useLocale();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  return (
    <main className={styles.page}>
      <header className={styles.header}>
        <HubUserLabel user={user} />
        <Button
          type="button"
          disabled={busy}
          onClick={async () => {
            setBusy(true);
            try {
              await logout();
            } catch (error) {
              setError(String(error));
              setBusy(false);
            }
          }}
        >
          {t("Sign out")}
        </Button>
      </header>
      {error && <ErrorNotice error={error} local />}
      {empty && (
        <Section className={styles.welcome}>
          <h1>{t("Add a node to get started")}</h1>
          <p>
            {t(
              "A node is a machine of yours that runs cxz. It connects to this hub by itself, and only you can open it.",
            )}
          </p>
        </Section>
      )}
      <NodesSection user={user} hold={hold} />
      {!empty && (
        <>
          <UpdatesSection user={user} />
          <AccountsSection />
          <SkillsSection />
          <TokensSection hold={hold} />
        </>
      )}
      <footer className={styles.footer}>
        {!empty && (
          <RouteLink to="/session" search={{}}>
            {t("Back to sessions")}
          </RouteLink>
        )}
        <RouteLink to="/log">{t("Logs")}</RouteLink>
      </footer>
    </main>
  );
}
