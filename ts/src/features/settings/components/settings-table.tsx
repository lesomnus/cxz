import type { ReactNode } from "react";
import { TableHead } from "@lesomnus/nox";
import resourceTableStyles from "#src/shared/components/resource-table.module.css";
import styles from "./settings-table.module.css";

/** A list within a settings topic: what it is, what adds to it, and its rows. */
export function SettingsList({
  id,
  title,
  summary,
  action,
  children,
}: {
  id: string;
  title: string;
  summary: string;
  action?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className={styles.section} aria-labelledby={id}>
      <header className={styles.heading}>
        <div>
          <h2 id={id}>{title}</h2>
          <p>{summary}</p>
        </div>
        {action}
      </header>
      {children}
    </section>
  );
}

export function SettingsListNote({ children }: { children: ReactNode }) {
  return (
    <small className={styles.empty} role="status">
      {children}
    </small>
  );
}

/** A row's name over what there is to say about it. */
export function SettingsRowName({
  name,
  detail,
}: {
  name: string;
  detail?: string;
}) {
  return (
    <TableHead scope="row">
      <span className={resourceTableStyles.identity}>
        <span className={resourceTableStyles.identityTitle} title={name}>
          {name}
        </span>
        <span className={resourceTableStyles.identityDetail} title={detail}>
          {detail}
        </span>
      </span>
    </TableHead>
  );
}
