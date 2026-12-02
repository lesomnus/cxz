import { createContext, useContext, useMemo } from "react";
import type { Connection } from "#src/shared/api/connection.ts";
import type { ResourceInventory } from "#src/shared/api/resource-inventory.ts";
import { ConnectionScope } from "#src/shared/navigation/resource-route.ts";

type Inventory = ReturnType<ResourceInventory["snapshot"]>;

export type ConnectionInventory = {
  handle: string;
  connection: Connection;
  inventory: Inventory;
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
