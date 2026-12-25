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
  resourceLocation,
  sessionLocation,
  projectLocation,
  accountLocation,
  taskLocation,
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
      if (
        location.pathname !== "/log" &&
        location.pathname !== "/settings/logs"
      )
        throw error;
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
const taskSearch = (
  s: Record<string, unknown>,
): { project?: string; assignee?: string; run?: string } => {
  const value = (key: string) =>
    typeof s[key] === "string" && (s[key] as string).length <= 256
      ? (s[key] as string)
      : undefined;
  return {
    project: value("project"),
    assignee: value("assignee"),
    run: value("run"),
  };
};
const taskFilters = (
  search: Record<string, unknown>,
): { assignee?: string; run?: string } => {
  const { assignee, run } = taskSearch(search);
  return { assignee, run };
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
  validateSearch: taskSearch,
  beforeLoad: ({ search }) => {
    if (search.project) {
      const location = taskLocation(search);
      throw redirect({
        ...location,
        search: { ...location.search, conn: search.conn },
        replace: true,
      });
    }
  },
});
const taskRoute = createRoute({
  getParentRoute: () => resourceRoutes,
  path: "task/$taskId",
  staticData: { resource: "tasks" },
  validateSearch: taskSearch,
  beforeLoad: ({ search, params }) => {
    if (search.project) {
      const location = taskLocation({ ...search, task: params.taskId });
      throw redirect({
        ...location,
        search: { ...location.search, conn: search.conn },
        replace: true,
      });
    }
  },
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
const auxiliaryRoute = createRoute({
  getParentRoute: () => resourceRoutes,
  path: "auxiliary",
  beforeLoad: ({ search }) => {
    throw redirect({ to: "/setting/auxiliary", search, replace: true });
  },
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
const legacyLogsRoute = createRoute({
  getParentRoute: () => settingsRoute,
  path: "logs",
  beforeLoad: () => {
    throw redirect({ to: "/log", replace: true });
  },
});
const notFoundRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "$",
  component: RouteView,
  staticData: { resource: "not-found" },
  beforeLoad: ({ location }) => {
    const legacy = /^\/c\/([^/]+)(\/.+)?\/?$/.exec(location.pathname);
    if (legacy) {
      const [, handle, path = "/session"] = legacy;
      let conn: string;
      try {
        conn = decodeURIComponent(handle!);
      } catch {
        return;
      }
      // Only redirect client routes. In particular, do not reinterpret RPC
      // URLs or allow a legacy path to redirect off this origin.
      if (path === "/auxiliary") {
        throw redirect({
          to: "/setting/auxiliary",
          search: { conn },
          replace: true,
        });
      }
      if (/^\/(session|project|task|account|search|errors)(\/|$)/.test(path)) {
        throw redirect({
          href:
            path +
            stringifyRouteSearch({ ...location.search, conn }) +
            (location.hash ? `#${location.hash}` : ""),
          replace: true,
        });
      }
    }
    const parts = location.pathname.split("/").filter(Boolean);
    const query = location.search as Record<string, unknown>;
    const conn = typeof query.conn === "string" ? query.conn : undefined;
    let handle: string | undefined;
    try {
      handle = parts[1] && decodeURIComponent(parts[1]);
    } catch {
      return;
    }
    if (parts.length > 2) return;
    if (parts[0] === "sessions")
      throw redirect({
        ...(handle
          ? sessionLocation(
              handle,
              conn,
              typeof query.seq === "string" ? query.seq : undefined,
            )
          : resourceLocation("sessions", conn)),
        replace: true,
      });
    if (parts[0] === "projects" && !handle)
      throw redirect({
        ...projectLocation(
          typeof query.project === "string" ? query.project : undefined,
          conn,
        ),
        replace: true,
      });
    if (parts[0] === "accounts" && !handle)
      throw redirect({
        ...accountLocation(
          typeof query.account === "string" ? query.account : undefined,
          conn,
        ),
        replace: true,
      });
    if (parts[0] === "tasks" && !handle)
      throw redirect({
        ...taskLocation(
          {
            ...taskSearch(query),
            task: typeof query.task === "string" ? query.task : undefined,
          },
          conn,
        ),
        replace: true,
      });
    if (parts[0] === "auxiliary" && !handle)
      throw redirect({ to: "/setting/auxiliary", replace: true });
    if (parts[0] === "search" && !handle)
      throw redirect({
        ...resourceLocation("search", conn),
        replace: true,
      });
    if (
      parts[0] === "settings" &&
      (!handle ||
        ["general", "editor", "auxiliary", "connections", "logs"].includes(
          handle,
        ))
    ) {
      const to =
        handle === "logs"
          ? "/setting/logs"
          : handle === "editor"
            ? "/setting/editor"
            : handle === "auxiliary"
              ? "/setting/auxiliary"
              : handle === "connections"
                ? "/setting/connection"
                : "/setting/general";
      throw redirect({ to, replace: true });
    }
  },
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
    auxiliaryRoute,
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
    legacyLogsRoute,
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
  const legacyTask = taskRoute.useParams({ shouldThrow: false });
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
      project:
        scopedTask?.projectId ??
        scopedTasks?.projectId ??
        detailTaskSearch?.project ??
        listTaskSearch?.project,
      task: scopedTask?.taskId ?? legacyTask?.taskId,
    },
    memoryProject: memoryDocument?.projectId ?? memoryProject?.projectId,
    memory: memoryDocument?.memoryId,
  };
}
