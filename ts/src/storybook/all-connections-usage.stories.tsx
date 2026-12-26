import { useState } from "react";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import {
  ConnectionScope,
  WorkspaceConnectionAccess,
  WorkspaceInventories,
} from "#src/app/workspace-connections.ts";
import { createWorkspaceRouter } from "#src/app/router.tsx";
import { AccountsPage } from "#src/pages/accounts/accounts-page.tsx";
import type { ConnectionProblem } from "#src/shared/api/connection-state.ts";
import { resourceFixture } from "./resource-fixture";

function Preview({
  detached = false,
  failing = false,
  again = false,
  old = false,
  shared = false,
}: {
  detached?: boolean;
  failing?: boolean;
  /** `east` is the installation of `west` by another address. */
  again?: boolean;
  /** Managers from before installations had an ID. */
  old?: boolean;
  /** One account that a hub keeps is on both installations. */
  shared?: boolean;
}) {
  const [router] = useState(() => {
    const catalogs = [
      {
        handle: "@local",
        connection: resourceFixture({
          installationId: old ? "" : "one",
          hubAccount: shared ? "Team" : undefined,
        }),
      },
      ...["west", ...(again ? ["east"] : [])].map((name) => ({
        handle: `@${name}`,
        connection: resourceFixture({
          installationId: old ? "" : "two",
          usageMultiplier: () => 3,
          hubAccount: shared ? "Office" : undefined,
          usageFailures: failing ? 1000 : 0,
        }),
      })),
    ].map((catalog) => ({
      ...catalog,
      inventory: catalog.connection.inventory.snapshot(),
    }));
    const access = {
      unavailable: new Map<string, ConnectionProblem>(
        detached ? [["@box", "detached"]] : [],
      ),
      retry: () => undefined,
    };
    const names = [
      ...catalogs.map(({ handle }) => handle.slice(1)),
      ...(detached ? ["box"] : []),
    ];
    return createWorkspaceRouter(
      {
        shell: ({ children }) => (
          <ConnectionScope value="@local">
            <WorkspaceInventories value={catalogs}>
              <WorkspaceConnectionAccess value={access}>
                {children}
              </WorkspaceConnectionAccess>
            </WorkspaceInventories>
          </ConnectionScope>
        ),
        view: () => <AccountsPage c={catalogs[0]!.connection} sessions={[]} />,
        loadConnections: async () =>
          names.map((alias, index) => ({
            alias,
            handle: `@${alias}`,
            baseUrl: `/c/@${alias}`,
            primary: index === 0,
          })),
      },
      createMemoryHistory({ initialEntries: ["/account?scope=all"] }),
    );
  });
  return (
    <div style={{ display: "flex", height: "100dvh" }}>
      <RouterProvider router={router} />
    </div>
  );
}

const meta = {
  title: "Accounts/All connections",
  component: Preview,
  parameters: {
    layout: "fullscreen",
    docs: {
      description: {
        component:
          "Usage over every connection, added up in the browser from two in-memory installations. A connection that is not attached or that refuses is named with its reason and makes the total partial.",
      },
    },
  },
} satisfies Meta<typeof Preview>;
export default meta;
type Story = StoryObj<typeof meta>;
export const Complete: Story = {};
export const SameInstallation: Story = { args: { again: true } };
export const OldManagers: Story = { args: { again: true, old: true } };
export const Partial: Story = { args: { detached: true, failing: true } };
export const HubAccount: Story = { args: { shared: true } };
export const IncompleteHubAccount: Story = {
  args: { shared: true, detached: true },
};
