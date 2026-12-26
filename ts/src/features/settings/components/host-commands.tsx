import { CopyButton } from "#src/shared/components/copy-button.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import styles from "./installation-settings.module.css";

/** Commands for the installation's own host, each with what it does. */
export function HostCommands({
  commands,
}: {
  commands: readonly (readonly [command: string, description: string])[];
}) {
  return (
    <ul className={styles.commands} aria-label={t("Host commands")}>
      {commands.map(([command, description]) => (
        <li key={command}>
          <div className={styles.command}>
            <code>{command}</code>
            <CopyButton value={command} />
          </div>
          <small>{description}</small>
        </li>
      ))}
    </ul>
  );
}
