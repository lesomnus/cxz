import {
  createRootRouteWithContext,
  createRoute,
  createRouter,
  Outlet,
  redirect,
  useRouter,
  useRouterState,
  type RouterHistory,
} from "@tanstack/react-router";
import { type ComponentType, type PropsWithChildren, useCallback } from "react";
import {
  parseRouteSearch,
  stringifyRouteSearch,
} from "#src/shared/navigation/resource-route.ts";
import {
  isHub,
  localConnection,
  type RoutableConnection,
} from "#src/shared/api/routable-connections.ts";

export type ResourceView =
  | "sessions"
  | "projects"
  | "tasks"
  | "settings"
  | "accounts"
  | "search"
  | "memory"
  | "errors"
  | "logs"
  | "not-found";
export type SettingsTopic =
  | "general"
  | "editor"
  | "auxiliary"
  | "skills"
  | "mcp"
  | "records"
  | "installation"
  | "connections";
type WorkspaceRouterContext = {
  shell: ComponentType<PropsWithChildren>;
  view: ComponentType;
  loadConnections?: () => Promise<RoutableConnection[]>;
  refreshConnections?: () => Promise<void>;
};
declare module "@tanstack/react-router" {
  interface StaticDataRouteOption {
    resource?: ResourceView;
    settingsTopic?: SettingsTopic;
  }
  interface Register {
    router: ReturnType<typeof createWorkspaceRouter>;
  }
}
const rootRoute = createRootRouteWithContext<WorkspaceRouterContext>()({
  component: RouterShell,
  validateSearch: (search: Record<string, unknown>): { conn?: string } => ({
    conn:
      typeof search.conn === "string" && search.conn ? search.conn : undefined,
  }),
  beforeLoad: async ({ context, location }) => {
    try {
      const rows = (await context.loadConnections?.()) ?? [localConnection("")];
      return {
        connections: rows.filter((row) => !isHub(row)),
        hub: rows.find(isHub),
      };
    } catch (error) {
      if (location.pathname !== "/log") throw error;
      return { connections: [localConnection("")], hub: undefined };
    }
  },
});
export const useRouteConnections = () =>
  rootRoute.useRouteContext().connections;
/** The hub as a place to sign in, when that is all it is to this browser. */
export const useRouteHub = () => rootRoute.useRouteContext().hub;
export function useRefreshConnections() {
  const { refreshConnections } = rootRoute.useRouteContext();
  const router = useRouter();
  return useCallback(async () => {
    await refreshConnections?.();
    await router.invalidate();
  }, [refreshConnections, router]);
}
function RouterShell() {
  const { shell: Shell } = rootRoute.useRouteContext();
  return (
    <Shell>
      <Outlet />
    </Shell>
  );
}
function RouteView() {
  const { view: View } = rootRoute.useRouteContext();
  return <View />;
}
const indexRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/",
  beforeLoad: () => {
    throw redirect({ to: "/session", replace: true });
  },
});
const resourceRoutes = createRoute({
  getParentRoute: () => rootRoute,
  id: "resources",
  component: RouteView,
});
const sessionListRoute = createRoute({
  getParentRoute: () => resourceRoutes,
  path: "session",
  staticData: { resource: "sessions" },
});
const sessionRoute = createRoute({
  getParentRoute: () => resourceRoutes,
  path: "session/$sessionId",
  staticData: { resource: "sessions" },
  validateSearch: (s: Record<string, unknown>): { seq?: string } => ({
    seq:
      typeof s.seq === "string" && /^[1-9]\d*$/.test(s.seq) ? s.seq : undefined,
  }),
});
const projectsRoute = createRoute({
  getParentRoute: () => resourceRoutes,
  path: "project",
  staticData: { resource: "projects" },
});
const projectRoute = createRoute({
  getParentRoute: () => resourceRoutes,
  path: "project/$projectId",
  staticData: { resource: "projects" },
});
const accountsRoute = createRoute({
  getParentRoute: () => resourceRoutes,
  path: "account",
  staticData: { resource: "accounts" },
  validateSearch: (s: Record<string, unknown>): { scope?: "all" } => ({
    scope: s.scope === "all" ? "all" : undefined,
  }),
});
const accountRoute = createRoute({
  getParentRoute: () => resourceRoutes,
  path: "account/$accountId",
  staticData: { resource: "accounts" },
});
const taskFilters = (
  search: Record<string, unknown>,
): { assignee?: string; run?: string } => {
  const value = (key: string) => {
    const v = search[key];
    return typeof v === "string" && v.length <= 256 ? v : undefined;
  };
  return { assignee: value("assignee"), run: value("run") };
};
const projectTasksRoute = createRoute({
  getParentRoute: () => resourceRoutes,
  path: "project/$projectId/task",
  staticData: { resource: "tasks" },
  validateSearch: taskFilters,
});
const projectTaskRoute = createRoute({
  getParentRoute: () => resourceRoutes,
  path: "project/$projectId/task/$taskId",
  staticData: { resource: "tasks" },
  validateSearch: taskFilters,
});
const tasksRoute = createRoute({
  getParentRoute: () => resourceRoutes,
  path: "task",
  staticData: { resource: "tasks" },
  validateSearch: taskFilters,
});
const taskRoute = createRoute({
  getParentRoute: () => resourceRoutes,
  path: "task/$taskId",
  staticData: { resource: "tasks" },
  validateSearch: taskFilters,
});
const errorsRoute = createRoute({
  getParentRoute: () => resourceRoutes,
  path: "errors",
  staticData: { resource: "errors" },
});
const searchRoute = createRoute({
  getParentRoute: () => resourceRoutes,
  path: "search",
  staticData: { resource: "search" },
});
const projectMemoryRoute = createRoute({
  getParentRoute: () => resourceRoutes,
  path: "project/$projectId/memory",
  staticData: { resource: "memory" },
});
const memoryDocumentRoute = createRoute({
  getParentRoute: () => resourceRoutes,
  path: "project/$projectId/memory/$memoryId",
  staticData: { resource: "memory" },
});
const settingsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "setting",
  component: RouteView,
});
const settingsIndexRoute = createRoute({
  getParentRoute: () => settingsRoute,
  path: "/",
  beforeLoad: () => {
    throw redirect({ to: "/setting/general", replace: true });
  },
});
const generalRoute = createRoute({
  getParentRoute: () => settingsRoute,
  path: "general",
  staticData: { resource: "settings", settingsTopic: "general" },
});
const editorRoute = createRoute({
  getParentRoute: () => settingsRoute,
  path: "editor",
  staticData: { resource: "settings", settingsTopic: "editor" },
});
const connectionsRoute = createRoute({
  getParentRoute: () => settingsRoute,
  path: "connection",
  staticData: { resource: "settings", settingsTopic: "connections" },
});
const auxiliarySettingsRoute = createRoute({
  getParentRoute: () => settingsRoute,
  path: "auxiliary",
  staticData: { resource: "settings", settingsTopic: "auxiliary" },
});
const skillSettingsRoute = createRoute({
  getParentRoute: () => settingsRoute,
  path: "skill",
  staticData: { resource: "settings", settingsTopic: "skills" },
});
const mcpSettingsRoute = createRoute({
  getParentRoute: () => settingsRoute,
  path: "mcp",
  staticData: { resource: "settings", settingsTopic: "mcp" },
});
const recordSettingsRoute = createRoute({
  getParentRoute: () => settingsRoute,
  path: "record",
  staticData: { resource: "settings", settingsTopic: "records" },
});
const installationRoute = createRoute({
  getParentRoute: () => settingsRoute,
  path: "installation",
  staticData: { resource: "settings", settingsTopic: "installation" },
});
const logsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "log",
  component: RouteView,
  staticData: { resource: "logs" },
});
const notFoundRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "$",
  component: RouteView,
  staticData: { resource: "not-found" },
});
const routeTree = rootRoute.addChildren([
  indexRoute,
  resourceRoutes.addChildren([
    sessionListRoute,
    sessionRoute,
    projectsRoute,
    projectRoute,
    accountsRoute,
    accountRoute,
    tasksRoute,
    taskRoute,
    projectTasksRoute,
    projectTaskRoute,
    searchRoute,
    errorsRoute,
    projectMemoryRoute,
    memoryDocumentRoute,
  ]),
  logsRoute,
  settingsRoute.addChildren([
    settingsIndexRoute,
    generalRoute,
    editorRoute,
    auxiliarySettingsRoute,
    skillSettingsRoute,
    mcpSettingsRoute,
    recordSettingsRoute,
    installationRoute,
    connectionsRoute,
  ]),
  notFoundRoute,
]);
export function createWorkspaceRouter(
  context: WorkspaceRouterContext,
  history?: RouterHistory,
) {
  return createRouter({
    routeTree,
    context,
    history,
    parseSearch: parseRouteSearch,
    stringifySearch: stringifyRouteSearch,
    pathParamsAllowedCharacters: ["@"],
    defaultPreload: false,
    trailingSlash: "never",
    scrollRestoration: false,
  });
}
export function useWorkspaceRoute() {
  const match = useRouterState({ select: (state) => state.matches.at(-1) });
  const scopedTask = projectTaskRoute.useParams({ shouldThrow: false });
  const scopedTasks = projectTasksRoute.useParams({ shouldThrow: false });
  const unscopedTask = taskRoute.useParams({ shouldThrow: false });
  const scopedTaskSearch = projectTaskRoute.useSearch({ shouldThrow: false });
  const scopedTasksSearch = projectTasksRoute.useSearch({ shouldThrow: false });
  const detailTaskSearch = taskRoute.useSearch({ shouldThrow: false });
  const listTaskSearch = tasksRoute.useSearch({ shouldThrow: false });
  const memoryDocument = memoryDocumentRoute.useParams({ shouldThrow: false });
  const memoryProject = projectMemoryRoute.useParams({ shouldThrow: false });
  const { conn } = rootRoute.useSearch();
  const taskFilters =
    scopedTaskSearch ?? scopedTasksSearch ?? detailTaskSearch ?? listTaskSearch;
  const resource = match?.staticData.resource ?? "sessions";
  return {
    resource,
    conn,
    settingsTopic: match?.staticData.settingsTopic ?? "general",
    session: sessionRoute.useParams({ shouldThrow: false })?.sessionId ?? "",
    seq: sessionRoute.useSearch({ shouldThrow: false })?.seq,
    account: accountRoute.useParams({ shouldThrow: false })?.accountId ?? "",
    accountScope: accountsRoute.useSearch({ shouldThrow: false })?.scope,
    project: projectRoute.useParams({ shouldThrow: false })?.projectId,
    tasks: {
      assignee: taskFilters?.assignee,
      run: taskFilters?.run,
      project: scopedTask?.projectId ?? scopedTasks?.projectId,
      task: scopedTask?.taskId ?? unscopedTask?.taskId,
    },
    memoryProject: memoryDocument?.projectId ?? memoryProject?.projectId,
    memory: memoryDocument?.memoryId,
  };
}
