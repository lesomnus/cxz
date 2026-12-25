import type { ReactNode } from "react";
import {
  Table,
  TableBody,
  TableHead,
  TableHeader,
  TableRow,
  TableSection,
} from "@lesomnus/nox";
import resourceTableStyles from "#src/shared/components/resource-table.module.css";
import { t } from "#src/shared/i18n/i18n.ts";
import styles from "./hub.module.css";

/** Things a hub keeps, one a row: a name, two columns, and what to do with it. */
export function HubTable({
  label,
  columns,
  children,
}: {
  label: string;
  columns: readonly string[];
  children: ReactNode;
}) {
  return (
    <TableSection>
      <Table
        className={`${resourceTableStyles.panelTable} ${resourceTableStyles.layout}`}
        aria-label={label}
        stickyHeader={false}
      >
        <colgroup>
          <col />
          <col className={styles.switchColumn} />
          <col className={styles.nodesColumn} />
          <col className={styles.actionsColumn} />
        </colgroup>
        <TableHeader>
          <TableRow>
            {columns.map((column) => (
              <TableHead key={column}>{column}</TableHead>
            ))}
            <TableHead aria-label={t("Actions")} />
          </TableRow>
        </TableHeader>
        <TableBody>{children}</TableBody>
      </Table>
    </TableSection>
  );
}

export function HubItemName({
  name,
  detail,
}: {
  name: string;
  detail: string;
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

/** The statuses that mean the same for whatever is brought to a node. */
export function nodeStatusText(
  status:
    | "synced"
    | "pending"
    | "conflict"
    | "kept"
    | "failed"
    | "needs_update"
    | "detached",
) {
  switch (status) {
    case "synced":
      return t("synced");
    case "pending":
      return t("on its way");
    case "conflict":
      return t("changed there");
    case "kept":
      return t("keeps its own");
    case "failed":
      return t("did not take it");
    case "needs_update":
      return t("needs an update of cxz");
    case "detached":
      return t("once it attaches");
  }
}
