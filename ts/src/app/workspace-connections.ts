import { createContext, useContext, useMemo } from "react";
import type { Connection } from "#src/shared/api/connection.ts";
import type { ResourceInventory } from "#src/shared/api/resource-inventory.ts";
import type { Account } from "#gen/cxz/account_pb";
import { standaloneConnection } from "#src/shared/api/routable-connections.ts";

export const ConnectionScope = createContext(standaloneConnection);

type Inventory = ReturnType<ResourceInventory["snapshot"]>;

export type ConnectionInventory = {
  handle: string;
  connection: Connection;
  inventory: Inventory;
  projectBackend?: string;
  accounts?: readonly Account[];
};

export const WorkspaceInventories = createContext<
  readonly ConnectionInventory[] | undefined
>(undefined);
export const WorkspaceInventoriesProvider = WorkspaceInventories.Provider;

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
