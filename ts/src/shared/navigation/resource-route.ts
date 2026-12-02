import { Id } from "@lesomnus/payday/pdid";
import { createContext, useContext, useMemo } from "react";
import { standaloneConnection } from "#src/shared/api/routable-connections.ts";

export const ConnectionScope = createContext(standaloneConnection);

// Sequence numbers can exceed JavaScript's safe integer range.
export function parseRouteSearch(search: string) {
  const values = Object.fromEntries(new URLSearchParams(search));
  // Older links JSON-quoted numeric strings to preserve their type.
  if (/^"[1-9]\d*"$/.test(values.seq ?? ""))
    values.seq = values.seq.slice(1, -1);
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
  connection?: string,
) {
  return { to: resourcePaths[resource], search: { connection } };
}
export function sessionLocation(
  session: string | Parameters<typeof resourceHandle>[0],
  connection = standaloneConnection,
  seq?: string,
) {
  return {
    to: "/session/$sessionId" as const,
    search: { connection, seq },
    params: {
      sessionId:
        typeof session === "string" ? session : resourceHandle(session),
    },
  };
}
export function projectLocation(
  project?: string,
  connection = standaloneConnection,
) {
  return project
    ? {
        to: "/project/$projectId" as const,
        params: { projectId: project },
        search: { connection },
      }
    : resourceLocation("projects");
}
export function memoryLocation(
  project: string | Parameters<typeof resourceHandle>[0],
  memory?: string,
  connection = standaloneConnection,
) {
  const projectId =
    typeof project === "string" ? project : resourceHandle(project);
  return memory
    ? {
        to: "/project/$projectId/memory/$memoryId" as const,
        params: { projectId, memoryId: memory },
        search: { connection },
      }
    : {
        to: "/project/$projectId/memory" as const,
        params: { projectId },
        search: { connection },
      };
}
export function accountLocation(
  account?: string,
  connection = standaloneConnection,
) {
  return account
    ? {
        to: "/account/$accountId" as const,
        params: { accountId: account },
        search: { connection },
      }
    : resourceLocation("accounts", connection);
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
  connection = standaloneConnection,
) {
  const projectId =
    typeof project === "string" ? project : project && resourceHandle(project);
  const taskId = typeof task === "string" ? task : task && resourceHandle(task);
  if (projectId) {
    return taskId
      ? {
          to: "/project/$projectId/task/$taskId" as const,
          params: { projectId, taskId },
          search: { connection, ...search },
        }
      : {
          to: "/project/$projectId/task" as const,
          params: { projectId },
          search: { connection, ...search },
        };
  }
  return taskId
    ? {
        to: "/task/$taskId" as const,
        params: { taskId },
        search: { connection, ...search },
      }
    : { to: "/task" as const, search: { connection, ...search } };
}

export function useResourceRoutes() {
  const connection = useContext(ConnectionScope);
  return useMemo(
    () => ({
      resourceLocation: (resource: keyof typeof resourcePaths) =>
        resourceLocation(
          resource,
          resource === "sessions" || resource === "projects"
            ? undefined
            : connection,
        ),
      sessionLocation: (
        session: Parameters<typeof sessionLocation>[0],
        seq?: string,
        target = connection,
      ) => sessionLocation(session, target, seq),
      projectLocation: (project?: string, target = connection) =>
        projectLocation(project, target),
      memoryLocation: (
        project: Parameters<typeof memoryLocation>[0],
        memory?: string,
      ) => memoryLocation(project, memory, connection),
      accountLocation: (account?: string) =>
        accountLocation(account, connection),
      taskLocation: (task: Parameters<typeof taskLocation>[0]) =>
        taskLocation(task, connection),
    }),
    [connection],
  );
}
