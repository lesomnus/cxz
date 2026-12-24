import type { HubUser } from "#src/shared/api/hub.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import styles from "./hub.module.css";

/** Who is signed in. The access token's own user has no email. */
export function HubUserLabel({ user }: { user: HubUser }) {
  const title = user.name || user.email || t("Administrator");
  return (
    <div className={styles.user} role="group" aria-label={t("Signed in as")}>
      <span className={styles.userName} title={title}>
        {title}
      </span>
      {user.email && user.email !== title && (
        <span className={styles.userEmail} title={user.email}>
          {user.email}
        </span>
      )}
      {user.admin && <span className={styles.badge}>{t("admin")}</span>}
    </div>
  );
}
