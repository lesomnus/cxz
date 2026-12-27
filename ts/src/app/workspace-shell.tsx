import { Icon } from "#src/shared/icons/icon.tsx";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import { projectId } from "#src/shared/api/project-id.ts";
import { SidebarHint } from "#src/shared/navigation/sidebar-hint.tsx";
import { useBackgroundSessions } from "#src/features/session/model/use-background-sessions.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import {
  type PropsWithChildren,
  useEffect,
  useCallback,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import type { Session } from "#gen/cxz/session_pb";
import { ContainerState } from "#gen/cxz/project_pb";
import { ActionMenu, ValueMenu } from "@lesomnus/nox";
import { Connection } from "#src/shared/api/connection.ts";
import { ProfileMenu } from "./profile-menu";
import { ErrorCenter } from "./error-center";
import { ErrorCenterProvider } from "#src/shared/errors/error-context.tsx";
import { SessionTreeGroup } from "#src/features/session/components/session-tree.tsx";
import { ResourcePanel } from "#src/shared/components/resource-panel.tsx";
import { ConnectionIcon } from "#src/shared/components/connection-icon.tsx";
import { SessionCreate } from "#src/features/session/components/session-create.tsx";
import { useScrollbars } from "#src/shared/scroll/scrollbars.ts";
import { useResourceInventory } from "#src/shared/api/resource-inventory.ts";
import { key } from "@lesomnus/payday/store";
import { RouteLink } from "#src/shared/navigation/route-link.tsx";
import { useRouteConnections, useWorkspaceRoute } from "./router";
import { useWorkspaceProject } from "./use-workspace-project";
import { ResourceIcon } from "#src/shared/navigation/resource-icon.tsx";
import { WorkspaceContext } from "./workspace-context";
import {
  type ConnectionInventory,
  useWorkspaceInventories,
} from "./workspace-connections";
import pageStyles from "#src/shared/components/resource-page.module.css";
import panelStyles from "#src/shared/components/resource-panel.module.css";
import { useSessionAttention } from "#src/features/session/model/use-session-attention.ts";
import { resumableStates } from "#src/features/session/model/session-actions.ts";
import { useSettings } from "#src/shared/settings/settings.ts";
import {
  ConnectionScope,
  matchesResource,
  useResourceRoutes,
} from "#src/shared/navigation/resource-route.ts";
type WorkspaceProps = {
  connection: Connection;
  logout: () => Promise<void>;
  exitLabel?: string;
} & PropsWithChildren;
const connectionFilterIcon = (
  <Icon name="plug" size="var(--ui-icon-size-small)" />
);

export function Workspace(props: WorkspaceProps) {
  const route = useWorkspaceRoute();
  const [compact, setCompact] = useState(
    () => window.matchMedia("(max-width: 700px)").matches,
  );
  useEffect(() => {
    const media = window.matchMedia("(max-width: 700px)");
    const update = () => setCompact(media.matches);
    update();
    media.addEventListener("change", update);
    return () => media.removeEventListener("change", update);
  }, []);
  return (
    <ErrorCenterProvider
      store={props.connection.errors}
      localErrors={compact && route.resource === "sessions" && !!route.session}
    >
      <WorkspaceContent {...props} />
    </ErrorCenterProvider>
  );
}
function WorkspaceContent({
  connection: c,
  logout,
  exitLabel = t("Sign out"),
  children,
}: WorkspaceProps) {
  const {
    projectLocation,
    resourceLocation,
    sessionLocation,
    taskLocation,
    memoryLocation,
  } = useResourceRoutes();
  useLocale();
  useScrollbars();
  useEffect(() => c.conversations.mount(), [c]);
  const route = useWorkspaceRoute();
  const resource = route.resource === "not-found" ? "sessions" : route.resource;
  const inventory = useResourceInventory(c);
  const catalogs = useWorkspaceInventories(c, inventory);
  const routableConnections = useRouteConnections();
  const [panelConnection, setPanelConnection] = useState("");
  const selectedCatalog = catalogs.find(
    ({ handle }) => handle === panelConnection,
  );
  const panelCatalogs = selectedCatalog
    ? catalogs.filter(
        (catalog) =>
          catalog === selectedCatalog ||
          (!!route.session && catalog.connection === c),
      )
    : catalogs;
  useEffect(() => {
    for (const project of inventory.projects) {
      if (!project.status) continue;
      const id = projectId(project);
      c.errors.observe(
        JSON.stringify([c.baseUrl, "project-status", id]),
        project.status.error ?? "",
        {
          source: "resource",
          origin: {
            kind: "runtime",
            operation: "project-status",
            state: project.status.containerState
              ? ContainerState[project.status.containerState]
              : project.status.provisionState,
            step: project.status.provisionStep,
            containerName: project.status.containerName,
            containerId: project.status.containerId,
          },
          subject: {
            kind: "project",
            id,
            alias: project.alias,
            name: project.name,
          },
          connection: c.baseUrl,
          project: id,
          method: "Project runtime",
          target: project.name || project.alias || id,
        },
      );
    }
  }, [c, inventory.projects]);
  const selectedSession = inventory.sessions.find((s) =>
    matchesResource(s, route.session),
  );
  const currentProject = useWorkspaceProject(
    c,
    inventory.projects,
    route,
    selectedSession,
  );
  const session = selectedSession?.runtimeId ?? route.session;
  // Keep the session panel mounted across list/conversation navigation so its
  // position and reserved space can animate together.
  const hasResourcePanel = resource === "sessions";
  const settingsTopic = route.settingsTopic;
  const lastSession = useRef<{ id: string; handle?: string }>(undefined);
  if (route.resource === "sessions" && route.session)
    lastSession.current = {
      id: selectedSession?.alias || route.session,
      handle: catalogs.find(({ connection }) => connection === c)?.handle,
    };
  const [settingsFileOpen, setSettingsFileOpen] = useState(false);
  useEffect(() => setSettingsFileOpen(false), [resource, settingsTopic]);
  const [collapsed, setCollapsed] = useState<Set<string>>(new Set());
  const [addingSession, setAddingSession] = useState(false);
  const { store: settings, snapshot } = useSettings();
  const hideStopped = snapshot.document["session.panel.hideStopped"] === true;
  const projectCollapse =
    snapshot.document["session.panel.projectCollapse"] !== false;
  const [panelError, setPanelError] = useState("");
  const sessionPanel = useRef<HTMLElement>(null);
  const positionSessionMenu = useCallback((trigger: DOMRect) => {
    const header = sessionPanel.current?.querySelector("header");
    const edge = header?.getBoundingClientRect().right ?? trigger.right;
    const border = header
      ? parseFloat(getComputedStyle(header).borderRightWidth) || 0
      : 0;
    // Mirror the empty space, not the panel's visible border thickness.
    return {
      left: edge + Math.max(0, edge - border - trigger.right),
      top: trigger.top,
    };
  }, []);
  useEffect(() => setAddingSession(false), [resource, session]);
  const { unread, errors } = useSessionAttention(
    c,
    inventory.sessions,
    resource === "sessions" ? session : "",
  );
  const background = useBackgroundSessions(
    c,
    inventory.sessions,
    inventory.projects,
  );
  const projects = inventory.projects;
  const memoryProject =
    projects.find(
      (p) => currentProject && matchesResource(p, currentProject),
    ) ?? projects[0];
  function toggleProject(id: string) {
    setCollapsed((old) => {
      const next = new Set(old);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }
  function sidebarLink(
    view: "sessions" | "search" | "tasks" | "memory" | "projects",
  ) {
    const label = {
      sessions: t("Sessions"),
      search: t("Search"),
      tasks: t("Tasks"),
      memory: t("Memory"),
      projects: t("Projects"),
    }[view];
    const location =
      view === "projects"
        ? projectLocation(
            route.resource === "projects" ? undefined : currentProject,
          )
        : view === "sessions"
          ? route.resource === view
            ? resourceLocation(view)
            : lastSession.current
              ? sessionLocation(
                  lastSession.current.id,
                  undefined,
                  lastSession.current.handle,
                )
              : resourceLocation("sessions")
          : view === "tasks"
            ? taskLocation({ project: currentProject })
            : view === "memory"
              ? memoryProject
                ? memoryLocation(memoryProject)
                : projectLocation()
              : resourceLocation(view);
    return (
      <SidebarHint key={view} label={label}>
        <RouteLink
          {...location}
          activeOptions={{ exact: true }}
          className={`resource-link ${resource === view ? "active" : ""}`}
          aria-label={
            view === "sessions"
              ? t("Sessions view")
              : view === "projects"
                ? t("Projects view")
                : label
          }
          aria-current={resource === view ? "page" : undefined}
        >
          <ResourceIcon
            kind={view}
            unreadCount={view === "sessions" ? unread.size : 0}
            error={view === "sessions" && errors.size > 0}
          />
        </RouteLink>
      </SidebarHint>
    );
  }
  return (
    <WorkspaceContext.Provider
      value={{
        c,
        projects,
        sessions: inventory.sessions,
        sessionsLoading: inventory.loading.sessions,
        projectsLoading: inventory.loading.projects,
        inventoryError:
          inventory.errors.projects || inventory.errors.sessions
            ? String(inventory.errors.projects || inventory.errors.sessions)
            : "",
        settingsFileOpen,
        setSettingsFileOpen,
      }}
    >
      <div
        className={`workspace ${resource === "sessions" ? "sessions-open" : ""} ${resource === "accounts" ? "accounts-open" : ""} ${(session && resource === "sessions") || route.resource === "not-found" ? "conversation-open" : ""} ${!session || resource !== "sessions" ? "resource-open" : ""}`}
      >
        <nav className="resource-sidebar" aria-label={t("Resources")}>
          <span className="brand" aria-label="cxz">
            cxz
          </span>
          {(["sessions", "search", "tasks", "memory"] as const).map(
            sidebarLink,
          )}
          <div className="sidebar-footer">
            {sidebarLink("projects")}
            <ErrorCenter store={c.errors} />
            <ProfileMenu
              c={c}
              sessions={inventory.sessions}
              errors={c.errors}
              logout={logout}
              exitLabel={exitLabel}
              openSettings={() => setSettingsFileOpen(false)}
            />
          </div>
        </nav>
        {hasResourcePanel && (
          <ResourcePanelSlot
            slide={resource === "sessions"}
            open={!!route.session}
          >
            <ResourcePanel
              ref={sessionPanel}
              unreadSelector={
                resource === "sessions" ? '[data-unread="true"]' : undefined
              }
              className={resource === "sessions" ? "session-panel" : ""}
              headerControl={
                <ValueMenu
                  label={t("Connection")}
                  variant="compact"
                  value={selectedCatalog?.handle ?? ""}
                  valueIcon={connectionFilterIcon}
                  renderLabel={({ label }) => (
                    <span className={panelStyles.connectionName}>{label}</span>
                  )}
                  options={[
                    { value: "", label: t("All"), icon: connectionFilterIcon },
                    ...catalogs.map(({ handle, connection }) => ({
                      value: handle,
                      label: handle.replace(/^@/, ""),
                      icon: (
                        <ConnectionIcon
                          c={connection}
                          baseUrl={connection.baseUrl}
                          transport={
                            routableConnections.find(
                              (entry) => entry.handle === handle,
                            )?.entry?.transport
                          }
                        />
                      ),
                    })),
                  ]}
                  choose={setPanelConnection}
                />
              }
              actions={
                resource === "sessions" && (
                  <ActionMenu
                    label="Session panel options"
                    placement="right"
                    motion={{ from: "top-left", effect: "reveal" }}
                    position={positionSessionMenu}
                    triggerClassName="session-panel-menu-trigger"
                    items={[
                      {
                        label: "Add session",
                        icon: (
                          <Icon
                            name="add"
                            width="16"
                            height="16"
                            aria-hidden="true"
                          />
                        ),
                        run: () => setAddingSession(true),
                      },
                      {
                        label: projectCollapse
                          ? t("Disable project collapse")
                          : t("Enable project collapse"),
                        icon: (
                          <Icon
                            name={
                              projectCollapse
                                ? "collapse-projects"
                                : "expand-projects"
                            }
                            width="16"
                            height="16"
                            aria-hidden="true"
                          />
                        ),
                        run: () => {
                          try {
                            settings.set(
                              "session.panel.projectCollapse",
                              !projectCollapse,
                            );
                            setPanelError("");
                          } catch (error) {
                            setPanelError(String(error));
                          }
                        },
                      },
                      {
                        label: hideStopped
                          ? "Show stopped sessions"
                          : "Hide stopped sessions",
                        icon: (
                          <Icon
                            name={hideStopped ? "show" : "hide"}
                            width="16"
                            height="16"
                            aria-hidden="true"
                          />
                        ),
                        run: () => {
                          try {
                            settings.set(
                              "session.panel.hideStopped",
                              !hideStopped,
                            );
                            setPanelError("");
                          } catch (error) {
                            setPanelError(String(error));
                          }
                        },
                      },
                    ]}
                  />
                )
              }
              aria-label={
                resource === "sessions"
                  ? t("Session list")
                  : t("Settings navigation")
              }
            >
              <div
                className="session-tree"
                aria-label={t("Projects and sessions")}
              >
                {panelCatalogs.map((catalog) => (
                  <SessionPanelCatalog
                    key={catalog.handle}
                    catalog={catalog}
                    showConnection={panelCatalogs.length > 1}
                    selected={catalog.connection === c ? route.session : ""}
                    onlySelected={
                      !!selectedCatalog && catalog !== selectedCatalog
                    }
                    background={
                      catalog.connection === c ? background : undefined
                    }
                    collapsed={collapsed}
                    collapsible={projectCollapse}
                    hideStopped={hideStopped}
                    toggleProject={toggleProject}
                  />
                ))}
              </div>
              {resource === "sessions" && panelError && (
                <ErrorNotice error={panelError} />
              )}
            </ResourcePanel>
          </ResourcePanelSlot>
        )}
        {children}
        {addingSession && (
          <SessionCreate
            c={c}
            projects={projects}
            catalogs={catalogs}
            initialConnectionHandle={selectedCatalog?.handle}
            initialProject={projectId(selectedSession?.project)}
            centered
            close={() => setAddingSession(false)}
          />
        )}
      </div>
    </WorkspaceContext.Provider>
  );
}

function SessionPanelCatalog({
  catalog,
  showConnection,
  selected,
  onlySelected,
  background,
  collapsed,
  collapsible,
  hideStopped,
  toggleProject,
}: {
  catalog: ConnectionInventory;
  showConnection: boolean;
  selected: string;
  onlySelected: boolean;
  background?: ReadonlySet<string>;
  collapsed: ReadonlySet<string>;
  collapsible: boolean;
  hideStopped: boolean;
  toggleProject: (id: string) => void;
}) {
  const { connection, handle, inventory } = catalog;
  const unread = useSyncExternalStore(
    connection.attention.subscribe,
    connection.attention.snapshot,
  );
  const errors = useSyncExternalStore(
    connection.attention.subscribe,
    connection.attention.errorSnapshot,
  );
  const sessionsByProject = useMemo(() => {
    const grouped = new Map<string, Session[]>();
    for (const session of inventory.sessions) {
      if (
        !session.project ||
        ((onlySelected ||
          (hideStopped && resumableStates.has(session.status?.state ?? ""))) &&
          !matchesResource(session, selected))
      )
        continue;
      const id = key(session.project.id);
      const sessions = grouped.get(id) ?? [];
      sessions.push(session);
      grouped.set(id, sessions);
    }
    return grouped;
  }, [inventory.sessions, hideStopped, onlySelected, selected]);
  const projects = inventory.projects.flatMap((project) => {
    const items = sessionsByProject.get(key(project.id));
    if (!items) return [];
    const state = project.status?.containerState;
    const visible =
      state === ContainerState.ABSENT || state === ContainerState.STOPPED
        ? items.filter((s) => matchesResource(s, selected))
        : items;
    return visible.length ? [{ project, items: visible }] : [];
  });
  const error = inventory.errors.projects || inventory.errors.sessions;
  if (
    !projects.length &&
    !inventory.loading.projects &&
    !inventory.loading.sessions &&
    !error
  )
    return null;
  return (
    <ConnectionScope value={handle}>
      {showConnection && (
        <div className={pageStyles.connectionHeading}>
          {handle.replace(/^@/, "")}
        </div>
      )}
      {projects.map(({ project, items }) => {
        const id = `${handle}/${projectId(project)}`;
        return (
          <SessionTreeGroup
            key={id}
            project={project}
            items={items}
            loading={inventory.loading.sessions}
            selected={selected}
            unread={unread}
            errors={errors}
            background={background}
            open={!collapsed.has(id)}
            collapsible={collapsible}
            toggle={() => toggleProject(id)}
          />
        );
      })}
      {(inventory.loading.projects || inventory.loading.sessions) &&
        !projects.length && (
          <small className="tree-message">{t("Loading…")}</small>
        )}
      {!!error && <ErrorNotice error={String(error)} />}
    </ConnectionScope>
  );
}

function ResourcePanelSlot({
  slide,
  open,
  children,
}: PropsWithChildren<{ slide: boolean; open: boolean }>) {
  if (!slide) return <>{children}</>;
  return (
    <div
      className="session-panel-slot"
      data-open={open || undefined}
      aria-hidden={!open}
      inert={!open}
    >
      {children}
    </div>
  );
}
