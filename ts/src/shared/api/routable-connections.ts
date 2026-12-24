import { Code, ConnectError, createClient } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";
import { connectionName } from "./hub.ts";
import { Id } from "@lesomnus/payday/pdid";
import type { Connection } from "#gen/cxz/connection_pb";
import { ConnectionService } from "#gen/cxz/connection_svc_pb";

export const standaloneConnection = "@local";

export type RoutableConnection = {
  alias: string;
  handle: string;
  id?: string;
  baseUrl: string;
  primary: boolean;
  entry?: Connection;
};

/**
 * A hub that this browser may only sign in to. Its row says where people sign
 * in, and there is no installation behind it to open, ask or list.
 */
export const isHub = (connection: RoutableConnection) =>
  connection.entry?.transport === "hub";

/**
 * The next list, with what did not change kept as the same objects: a client
 * lives as long as its connection does, whoever else came or went.
 */
export function reconcileConnections(
  current: readonly RoutableConnection[],
  next: readonly RoutableConnection[],
) {
  const identity = ({ handle, id, baseUrl, entry }: RoutableConnection) =>
    JSON.stringify([handle, id, baseUrl, entry?.transport, entry?.target]);
  const known = new Map(current.map((item) => [identity(item), item]));
  const connections = next.map((item) => known.get(identity(item)) ?? item);
  const kept = new Set(connections);
  const before = new Set(current);
  return {
    connections,
    added: connections.filter((item) => !before.has(item)),
    removed: current.filter((item) => !kept.has(item)),
  };
}

export function localConnection(origin: string): RoutableConnection {
  return {
    alias: "local",
    handle: standaloneConnection,
    baseUrl: origin,
    primary: true,
  };
}

export function defaultConnection(connections: readonly RoutableConnection[]) {
  return connections.find((connection) => connection.primary) ?? connections[0];
}

export function resolveConnection(
  connections: readonly RoutableConnection[],
  handle: string,
) {
  return connections.find((connection) =>
    handle.startsWith("@")
      ? connection.handle === handle
      : connection.id === handle.toLowerCase(),
  );
}

export function webConnectionCatalog(origin: string) {
  const catalog = createClient(
    ConnectionService,
    createConnectTransport({ baseUrl: origin }),
  );
  let pending: Promise<RoutableConnection[]> | undefined;
  return {
    load: () =>
      (pending ??= read().catch((error: unknown) => {
        pending = undefined;
        throw error;
      })),
    /**
     * Asks again. The list is the asking person's, so signing in or out and
     * changing one's nodes all change it. What is known is kept when the
     * question fails.
     */
    refresh: async () => {
      const next = await read();
      pending = Promise.resolve(next);
    },
  };

  async function read() {
    try {
      const { items } = await catalog.list({}, { timeoutMs: 8000 });
      return items.flatMap((item): RoutableConnection[] => {
        if (!connectionName.test(item.name)) return [];
        if (
          item.transport !== "gateway" &&
          item.transport !== "hub" &&
          !(item.transport === "origin" && item.target === origin)
        )
          return [];
        const handle = `@${item.name}`;
        const id =
          item.id.length === 16 ? new Id(item.id).toString() : undefined;
        return [
          {
            alias: item.name,
            handle,
            id,
            baseUrl:
              item.transport === "gateway"
                ? `${origin}/c/${id ?? handle}`
                : origin,
            primary: item.isDefault,
            entry: item,
          },
        ];
      });
    } catch (error) {
      if (
        ![Code.Unimplemented, Code.NotFound, Code.Unauthenticated].includes(
          ConnectError.from(error).code,
        )
      )
        throw error;
      return [localConnection(origin)];
    }
  }
}
