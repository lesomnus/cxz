import { Icon, type IconName } from "#src/shared/icons/icon.tsx";
import {
  formatBytes,
  type SessionSize,
} from "#src/features/session/model/session-storage.ts";
import { EditableValue } from "#src/shared/components/editable-value.tsx";
import { useMemo, useState, useSyncExternalStore } from "react";
import { key } from "@lesomnus/payday/store";
import {
  Button,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
  TableScrollArea,
  SkeletonGroup,
  useRangeSelection,
} from "@lesomnus/nox";
import type { Account } from "#gen/cxz/account_pb";
import type { Project } from "#gen/cxz/project_pb";
import type { Session } from "#gen/cxz/session_pb";
import { AgentBrand } from "#src/shared/components/agent-brand.tsx";
import { SessionIndicator } from "#src/features/session/components/session-indicator.tsx";
import { Checkbox } from "#src/shared/components/checkbox.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import {
  ResourceNavigationButton,
  ResourceNavigationPlaceholder,
} from "#src/shared/components/resource-navigation-button.tsx";
import { SessionNavigationButton } from "#src/shared/components/session-navigation-button.tsx";
import {
  resourceHandle,
  useResourceRoutes,
} from "#src/shared/navigation/resource-route.ts";
import type { SessionControlConnection } from "#src/features/session/model/session-control-batch.ts";
import {
  editSession,
  validateSessionField,
} from "#src/features/session/model/session-edit.ts";
import { useSessionControls } from "./use-session-controls";
import { resumableStates } from "#src/features/session/model/session-actions.ts";
import {
  SessionTableMenu,
  SessionTableConfirmation,
  SessionTableFeedback,
} from "./session-table-controls";
import controlStyles from "./session-table-controls.module.css";
import styles from "./session-table.module.css";
import resourceTableStyles from "#src/shared/components/resource-table.module.css";

export function SessionTable({
  c,
  sessions,
  accounts,
  accountsLoading = false,
  projects = [],
  loading,
  addSession,
  showAccount = true,
  sizes,
  showProject = false,
  projectFirst = false,
  navigationIcon,
  showToolbar = true,
  title = t("Sessions"),
  horizontalScrollbar = false,
  scroll = "bounded",
  variant = "default",
}: {
  c: SessionControlConnection;
  sessions: Session[];
  accounts: Account[];
  accountsLoading?: boolean;
  projects?: Project[];
  loading?: boolean;
  addSession?: () => void;
  showAccount?: boolean;
  /** Measured sizes by runtime id; absent while they are still being read. */
  sizes?: Map<string, SessionSize>;
  showProject?: boolean;
  /** Put project identity before the session name in the all-sessions list. */
  projectFirst?: boolean;
  navigationIcon?: IconName;
  showToolbar?: boolean;
  title?: string;
  horizontalScrollbar?: boolean;
  /** Page lists use their existing scroll area; dashboards own bounded scrolling. */
  scroll?: "bounded" | "page";
  variant?: "default" | "compact" | "overview";
}) {
  const { projectLocation, accountLocation } = useResourceRoutes();
  const compact = variant !== "default";
  // Shown once something has been measured. A connection that cannot answer --
  // an older Manager, a project whose runtime is unreachable -- leaves the
  // column out rather than leaving an empty one in.
  const showSize = !!sizes?.size;
  const overview = variant === "overview";
  const pageScroll = scroll === "page";
  const Frame = pageScroll ? "div" : TableScrollArea;
  const scrollProps = pageScroll
    ? {}
    : {
        wheelBehavior: "instant" as const,
        scrollbarOffset: 0,
        horizontalScrollbar,
        scrollbarLabel: t("Session list"),
      };
  const completed = useSyncExternalStore(
    c.attention.subscribe,
    c.attention.completedSnapshot,
  );
  const [selected, select] = useState<Set<string>>(() => new Set());
  const controls = useSessionControls(c, (ids) =>
    select((previous) => {
      const next = new Set(previous);
      for (const id of ids) next.delete(id);
      return next;
    }),
  );
  const chosen = sessions.filter((s) => selected.has(s.runtimeId));

  const accountsById = useMemo(
    () => new Map(accounts.map((a) => [key(a.id), a])),
    [accounts],
  );
  const accountPending = (s: Session) =>
    !!(
      accountsLoading &&
      s.account &&
      !accountsById.has(key(s.account.id)) &&
      !s.account.name
    );
  const projectsById = useMemo(
    () => new Map(projects.map((project) => [key(project.id), project])),
    [projects],
  );
  const selection = useRangeSelection({
    items: sessions.map((session) => session.runtimeId),
    selected,
    onSelectionChange: select,
    disabled: !!(controls.busy || loading),
  });
  const stateHeading = (
    <TableHead scope="col" aria-label={compact ? t("State") : undefined}>
      {!compact && t("State")}
    </TableHead>
  );
  const addControl = addSession && (
    <Button
      type="button"
      className={controlStyles.addTrigger}
      aria-label={t("Add session")}
      disabled={loading || controls.busy}
      onClick={addSession}
    >
      <Icon name="add" aria-hidden="true" />
      <span>{t("Session")}</span>
    </Button>
  );

  return (
    <>
      {showToolbar && (
        <div className={controlStyles.toolbar}>
          <h2>{title}</h2>
          {controls.busy && (
            <span className={controlStyles.progress} role="status">
              {t("Working…")} {controls.progress.done}/{controls.progress.total}
            </span>
          )}
          <SessionTableMenu
            sessions={chosen}
            controls={controls}
            bulk
            disabled={loading}
          />
          {addControl}
          <SessionTableFeedback controls={controls} />
        </div>
      )}
      <SkeletonGroup
        className={styles.skeletonFrame}
        animated={showAccount && sessions.some(accountPending)}
      >
        <Frame
          {...scrollProps}
          className={`${styles.frame} ${resourceTableStyles.layout} ${pageScroll ? "" : styles.scroll} ${compact ? styles.compact : ""} ${overview ? styles.overview : ""}`}
          role="region"
          aria-label={t("Session list")}
        >
          <Table
            {...selection.getContainerProps()}
            className={`${styles.table} ${pageScroll ? resourceTableStyles.table : resourceTableStyles.panelTable}`}
            aria-label={t("Sessions")}
            aria-busy={loading}
            data-account-column={showAccount}
            data-project-column={showProject}
          >
            <colgroup>
              <col className={styles.selectionColumn} />
              {overview && <col className={styles.stateColumn} />}
              {showProject && projectFirst && (
                <col className={styles.projectColumn} />
              )}
              {!compact && <col className={styles.agentColumn} />}
              <col className={styles.nameColumn} />
              {!compact && <col className={styles.aliasColumn} />}
              {showAccount && <col className={styles.accountColumn} />}
              {showProject && !projectFirst && (
                <col className={styles.projectColumn} />
              )}
              {!overview && <col className={styles.stateColumn} />}
              {showSize && <col className={styles.sizeColumn} />}
              <col className={styles.actionsColumn} />
            </colgroup>
            <TableHeader>
              <TableRow>
                <TableHead scope="col" className={styles.selectionCell}>
                  <Checkbox
                    className={styles.cellCheckbox}
                    aria-label={t("Select all sessions")}
                    {...selection.getSelectAllProps()}
                  />
                </TableHead>
                {overview && stateHeading}
                {showProject && projectFirst && (
                  <TableHead scope="col">{t("Project")}</TableHead>
                )}
                {!compact && <TableHead scope="col" aria-label={t("Agent")} />}
                <TableHead scope="col">{t("Name")}</TableHead>
                {!compact && <TableHead scope="col">{t("Alias")}</TableHead>}
                {showAccount && (
                  <TableHead scope="col">{t("Account")}</TableHead>
                )}
                {showProject && !projectFirst && (
                  <TableHead scope="col">{t("Project")}</TableHead>
                )}
                {!overview && stateHeading}
                {showSize && (
                  <TableHead scope="col" className={styles.size}>
                    {t("Size")}
                  </TableHead>
                )}
                <TableHead
                  scope="col"
                  className={styles.actions}
                  aria-label={t("Controls")}
                >
                  {!showToolbar && (
                    <SessionTableMenu
                      sessions={chosen}
                      controls={controls}
                      bulk
                      iconTrigger
                      disabled={loading}
                      addSession={addSession}
                    />
                  )}
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {sessions.map((s) => {
                const name = s.name || s.alias || s.runtimeId;
                const account =
                  s.account && accountsById.get(key(s.account.id));
                const pendingAccount = accountPending(s);
                const accountAlias = account?.alias || s.account?.alias;
                const accountName =
                  account?.name ||
                  s.account?.name ||
                  account?.alias ||
                  s.account?.alias ||
                  "—";
                const checked = selected.has(s.runtimeId);
                const inactive = resumableStates.has(s.status?.state ?? "");
                const projectResource =
                  s.project &&
                  (projectsById.get(key(s.project.id)) || s.project);
                const project =
                  projectResource && resourceHandle(projectResource);
                const projectName =
                  projectResource?.name || projectResource?.alias || project;
                const projectCell = (
                  <TableCell className={styles.cardCell}>
                    {project ? (
                      <ResourceNavigationButton
                        {...projectLocation(project)}
                        name={projectName || project}
                        alias={projectResource?.alias}
                        inactive={inactive}
                      />
                    ) : (
                      "—"
                    )}
                  </TableCell>
                );
                const state = (
                  <TableCell className={styles.state}>
                    {compact ? (
                      <span className={styles.stateIndicator}>
                        <SessionIndicator session={s} variant="status" />
                      </span>
                    ) : (
                      stateLabel(s)
                    )}
                  </TableCell>
                );
                return (
                  <TableRow
                    key={s.runtimeId}
                    selected={checked}
                    data-inactive={inactive || undefined}
                  >
                    <TableCell className={styles.selectionCell}>
                      <Checkbox
                        className={styles.cellCheckbox}
                        aria-label={t("Select {name}", { name })}
                        {...selection.getCheckboxProps(s.runtimeId)}
                      />
                    </TableCell>
                    {overview && state}
                    {showProject && projectFirst && projectCell}
                    {!compact && (
                      <TableCell className={styles.agent}>
                        <AgentBrand agent={s.agent} />
                      </TableCell>
                    )}
                    {compact ? (
                      <TableCell
                        className={`${styles.name} ${styles.cardCell}`}
                      >
                        <SessionNavigationButton
                          session={s}
                          navigationIcon={navigationIcon}
                          unread={completed.has(s.runtimeId)}
                          inactive={inactive}
                        />
                      </TableCell>
                    ) : (
                      (["name", "alias"] as const).map((field) => (
                        <TableCell className={styles[field]} key={field}>
                          <fieldset
                            className={styles.editable}
                            disabled={controls.busy || loading}
                          >
                            <EditableValue
                              label={field === "name" ? t("Name") : t("Alias")}
                              value={s[field]}
                              monospace={field === "alias"}
                              validate={(value) =>
                                validateSessionField(field, value)
                              }
                              save={async (value) => {
                                const updated = await editSession(
                                  c.sessions,
                                  s.runtimeId,
                                  field,
                                  value,
                                );
                                c.store.apply("cxz.Session", [
                                  { key: updated.id, value: updated },
                                ]);
                              }}
                            />
                          </fieldset>
                        </TableCell>
                      ))
                    )}
                    {showAccount && (
                      <TableCell
                        className={styles.cardCell}
                        aria-busy={pendingAccount || undefined}
                      >
                        {pendingAccount ? (
                          <ResourceNavigationPlaceholder />
                        ) : accountAlias ? (
                          <ResourceNavigationButton
                            {...accountLocation(accountAlias)}
                            name={accountName}
                            alias={accountAlias}
                            inactive={inactive}
                          />
                        ) : (
                          accountName
                        )}
                      </TableCell>
                    )}
                    {showProject && !projectFirst && projectCell}
                    {!overview && state}
                    {showSize && (
                      <TableCell
                        className={styles.size}
                        aria-busy={!sizes!.has(s.runtimeId) || undefined}
                        title={sizeBreakdown(sizes!.get(s.runtimeId))}
                      >
                        {sizes!.has(s.runtimeId)
                          ? formatBytes(sizes!.get(s.runtimeId)!.total)
                          : "—"}
                      </TableCell>
                    )}
                    <TableCell className={resourceTableStyles.rowActionCell}>
                      <SessionTableMenu
                        sessions={[s]}
                        controls={controls}
                        disabled={loading}
                      />
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
          {!sessions.length && (
            <p className={styles.empty}>
              {loading ? t("Loading sessions…") : t("No sessions")}
            </p>
          )}
        </Frame>
      </SkeletonGroup>
      {!showToolbar && (
        <>
          {controls.busy && (
            <span className={controlStyles.progress} role="status">
              {t("Working…")} {controls.progress.done}/{controls.progress.total}
            </span>
          )}
          <SessionTableFeedback controls={controls} inline />
        </>
      )}
      <SessionTableConfirmation controls={controls} />
    </>
  );
}

function stateLabel(s: Session) {
  switch (s.status?.state) {
    case "running":
    case "working":
      return t("Working");
    case "waiting":
    case "waiting_input":
      return t("Waiting for input");
    case "idle":
      return t("Idle");
    case "created":
      return t("Not started");
    case "stopped":
      return t("Stopped");
    case "interrupted":
      return t("Interrupted");
    case "failed":
      return t("Failed");
    default:
      return t("Unknown");
  }
}

// The total is what the column compares; the parts are what a person acts on,
// and only the provider's transcripts are beyond any retention policy here.
function sizeBreakdown(size?: SessionSize) {
  if (!size) return undefined;
  return [
    t("Conversation: {value}", { value: formatBytes(size.journal) }),
    t("Provider transcripts: {value}", { value: formatBytes(size.provider) }),
    t("Agent files: {value}", { value: formatBytes(size.profile) }),
  ].join("\n");
}
