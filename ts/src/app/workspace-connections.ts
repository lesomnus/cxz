import { createContext, useContext, useMemo } from "react";
import type { Connection } from "#src/shared/api/connection.ts";
import type { ResourceInventory } from "#src/shared/api/resource-inventory.ts";
import type { Account } from "#gen/cxz/account_pb";
import type { HubUser } from "#src/shared/api/hub.ts";
import type { ConnectionProblem } from "#src/shared/api/connection-state.ts";
import { standaloneConnection } from "#src/shared/api/routable-connections.ts";

export const ConnectionScope = createContext(standaloneConnection);

type Inventory = ReturnType<ResourceInventory["snapshot"]>;

export type ConnectionInventory = {
  handle: string;
  connection: Connection;
  inventory: Inventory;
  accounts?: readonly Account[];
};

export const WorkspaceInventories = createContext<
  readonly ConnectionInventory[] | undefined
>(undefined);
export const WorkspaceInventoriesProvider = WorkspaceInventories.Provider;

export const WorkspaceConnectionAccess = createContext<
  | {
      unavailable: ReadonlyMap<string, ConnectionProblem>;
      retry: (handle: string) => Promise<void> | undefined;
    }
  | undefined
>(undefined);

/** The signed-in person of a hub of several; absent on a gateway of one owner. */
export const HubSession = createContext<
  | {
      user: HubUser;
      refreshConnections: () => Promise<void>;
      /** The hub refused this browser, and is asked whether it still knows it. */
      signedOut: () => void;
    }
  | undefined
>(undefined);

export function useWorkspaceConnection(current: Connection, baseUrl?: string) {
  const all = useContext(WorkspaceInventories);
  return baseUrl === current.baseUrl
    ? current
    : all?.find(({ connection }) => connection.baseUrl === baseUrl)?.connection;
}

export function useWorkspaceInventories(
  connection: Connection,
  inventory: Inventory,
) {
  const all = useContext(WorkspaceInventories);
  const handle = useContext(ConnectionScope);
  return useMemo(
    () => all ?? [{ handle, connection, inventory }],
    [all, handle, connection, inventory],
  );
}
