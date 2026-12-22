import { Id } from "@lesomnus/payday/pdid";
import { useContext, useMemo } from "react";
import {
  ConnectionScope,
  WorkspaceInventories,
  type ConnectionInventory,
} from "#src/app/workspace-connections.ts";

export { ConnectionScope };

declare module "@tanstack/react-router" {
  interface HistoryState {
    cxzConnection?: string;
  }
}

// Sequence numbers can exceed JavaScript's safe integer range.
export function parseRouteSearch(search: string) {
  const values = Object.fromEntries(new URLSearchParams(search));
  // Older links JSON-quoted numeric strings to preserve their type.
  if (/^"[1-9]\d*"$/.test(values.seq ?? ""))
    values.seq = values.seq.slice(1, -1);
  // Read links made before the connection query was shortened.
  if (values.connection !== undefined) {
    values.conn ??= values.connection;
    delete values.connection;
  }
  return values;
}
export function stringifyRouteSearch(search: Record<string, unknown>) {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(search))
    if (value !== undefined && value !== null) params.set(key, String(value));
  const result = params.toString();
  return result ? `?${result}` : "";
}

export function uuid(value: string): Uint8Array | undefined {
  if (!/^[\da-f]{8}-[\da-f]{4}-[\da-f]{4}-[\da-f]{4}-[\da-f]{12}$/i.test(value))
    return;
  const hex = value.replaceAll("-", "");
  return Uint8Array.from({ length: 16 }, (_, i) =>
    Number.parseInt(hex.slice(2 * i, 2 * i + 2), 16),
  );
}

export function resourceRef(value: string) {
  const id = uuid(value);
  return {
    key: id
      ? { case: "id" as const, value: id }
      : { case: "alias" as const, value },
  };
}

export function resourceHandle(resource: {
  id: Uint8Array;
  alias?: string;
  runtimeId?: string;
}) {
  return (
    resource.alias ||
    (resource.id.length === 16
      ? new Id(resource.id).toString()
      : resource.runtimeId || "")
  );
}

export function matchesResource(
  resource: { id: Uint8Array; alias?: string; runtimeId?: string },
  handle: string,
) {
  if (!handle) return false;
  const id = uuid(handle);
  if (id)
    return (
      resource.id.length === id.length &&
      resource.id.every((v, i) => v === id[i])
    );
  return resource.alias === handle || resource.runtimeId === handle;
}

export type RouteResource = "projects" | "sessions" | "accounts";

export function findResourceConnection(
  inventories: readonly ConnectionInventory[] | undefined,
  kind: RouteResource,
  handle: string,
  except?: string,
) {
  return inventories?.find(
    ({ handle: connection, accounts, inventory }) =>
      connection !== except &&
      (kind === "accounts" ? accounts : inventory[kind])?.some((row) =>
        matchesResource(row, handle),
      ),
  );
}

export const resourcePaths = {
  sessions: "/session",
  projects: "/project",
  tasks: "/task",
  accounts: "/account",
  search: "/search",
  errors: "/errors",
} as const;

export function resourceLocation(
  resource: keyof typeof resourcePaths,
  conn?: string,
) {
  return { to: resourcePaths[resource], search: { conn } };
}
export function sessionLocation(
  session: string | Parameters<typeof resourceHandle>[0],
  conn?: string,
  seq?: string,
) {
  return {
    to: "/session/$sessionId" as const,
    search: { conn, seq },
    params: {
      sessionId:
        typeof session === "string" ? session : resourceHandle(session),
    },
  };
}
export function projectLocation(project?: string, conn?: string) {
  return project
    ? {
        to: "/project/$projectId" as const,
        params: { projectId: project },
        search: { conn },
      }
    : resourceLocation("projects");
}
export function memoryLocation(
  project: string | Parameters<typeof resourceHandle>[0],
  memory?: string,
  conn?: string,
) {
  const projectId =
    typeof project === "string" ? project : resourceHandle(project);
  return memory
    ? {
        to: "/project/$projectId/memory/$memoryId" as const,
        params: { projectId, memoryId: memory },
        search: { conn },
      }
    : {
        to: "/project/$projectId/memory" as const,
        params: { projectId },
        search: { conn },
      };
}
export function accountLocation(account?: string, conn?: string) {
  return account
    ? {
        to: "/account/$accountId" as const,
        params: { accountId: account },
        search: { conn },
      }
    : resourceLocation("accounts", conn);
}
export function taskLocation(
  {
    task,
    project,
    ...search
  }: {
    task?: string | Parameters<typeof resourceHandle>[0];
    project?: string | Parameters<typeof resourceHandle>[0];
    assignee?: string;
    run?: string;
  },
  conn?: string,
) {
  const projectId =
    typeof project === "string" ? project : project && resourceHandle(project);
  const taskId = typeof task === "string" ? task : task && resourceHandle(task);
  if (projectId) {
    return taskId
      ? {
          to: "/project/$projectId/task/$taskId" as const,
          params: { projectId, taskId },
          search: { conn, ...search },
        }
      : {
          to: "/project/$projectId/task" as const,
          params: { projectId },
          search: { conn, ...search },
        };
  }
  return taskId
    ? {
        to: "/task/$taskId" as const,
        params: { taskId },
        search: { conn, ...search },
      }
    : { to: "/task" as const, search: { conn, ...search } };
}

export function useResourceRoutes() {
  const connection = useContext(ConnectionScope);
  const inventories = useContext(WorkspaceInventories);
  return useMemo(() => {
    function locate<T>(
      build: (conn?: string) => T,
      kind?: RouteResource,
      handle?: string,
      target = connection,
    ) {
      const collision =
        kind &&
        handle &&
        findResourceConnection(inventories, kind, handle, target);
      return {
        ...build(collision ? target : undefined),
        // Keep the client's scope for collections and for resources whose
        // creation or rename hasn't reached the inventory yet.
        state: { cxzConnection: target },
      };
    }
    const reference = (
      resource?: string | Parameters<typeof resourceHandle>[0],
    ) =>
      typeof resource === "string"
        ? resource
        : resource && resourceHandle(resource);
    return {
      resourceLocation: (resource: keyof typeof resourcePaths) =>
        locate(() => resourceLocation(resource)),
      sessionLocation: (
        session: Parameters<typeof sessionLocation>[0],
        seq?: string,
        target = connection,
      ) =>
        locate(
          (conn) => sessionLocation(session, conn, seq),
          "sessions",
          reference(session),
          target,
        ),
      projectLocation: (project?: string, target = connection) =>
        locate(
          (conn) => projectLocation(project, conn),
          "projects",
          project,
          target,
        ),
      memoryLocation: (
        project: Parameters<typeof memoryLocation>[0],
        memory?: string,
        target = connection,
      ) =>
        locate(
          (conn) => memoryLocation(project, memory, conn),
          "projects",
          reference(project),
          target,
        ),
      accountLocation: (account?: string) =>
        locate((conn) => accountLocation(account, conn), "accounts", account),
      taskLocation: (
        task: Parameters<typeof taskLocation>[0],
        target = connection,
      ) =>
        locate(
          (conn) => taskLocation(task, conn),
          "projects",
          reference(task.project),
          target,
        ),
    };
  }, [connection, inventories]);
}
