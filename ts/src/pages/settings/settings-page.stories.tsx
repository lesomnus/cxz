import { useContext, useEffect, useState } from "react";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { Provider } from "@lesomnus/payday/react";
import { create } from "@bufbuild/protobuf";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import { createWorkspaceRouter, useWorkspaceRoute } from "#src/app/router.tsx";
import { Workspace } from "#src/app/workspace-shell.tsx";
import { WorkspaceView } from "#src/app/workspace-view.tsx";
import { mcpFixture } from "#src/storybook/mcp-fixture.ts";
import { projectFixture } from "#src/storybook/project-fixture.ts";
import { recordsFixture } from "#src/storybook/records-fixture.ts";
import { skillFixture } from "#src/storybook/skill-fixture.ts";
import {
  ProjectListResponseSchema,
  ProjectWatchResponseSchema,
} from "#gen/cxz/project_svc_pb";
import {
  SessionListResponseSchema,
  SessionWatchResponseSchema,
} from "#gen/cxz/session_svc_pb";
import { ConnectionSchema } from "#gen/cxz/connection_pb";
import {
  AgentProfilesSchema,
  EngineInfoSchema,
  EngineMode,
  EngineReplySchema,
  InstallationModelDefaultsSchema,
  InstallationVersionSchema,
} from "#gen/cxz/installation_pb";
import { Code, ConnectError } from "@connectrpc/connect";
import type { Connection } from "#src/shared/api/connection.ts";
import { SettingsPage } from "./settings-page";
import { WorkspaceContext } from "#src/app/workspace-context.tsx";
import { LocaleProvider } from "#src/shared/i18n/i18n-react.tsx";

const connections = {
  list: async () => ({
    items: [
      create(ConnectionSchema, {
        name: "This server",
        target: "https://cxz.example",
        transport: "connect",
        isDefault: true,
        readOnly: true,
      }),
      create(ConnectionSchema, {
        name: "Staging",
        target: "https://staging.cxz.example",
        transport: "connect",
      }),
    ],
  }),
};
function PreviewView() {
  const route = useWorkspaceRoute();
  const workspace = useContext(WorkspaceContext)!;
  return route.resource === "settings" ? (
    <SettingsPage
      c={workspace.c}
      sessions={workspace.sessions}
      connections={connections}
      topic={route.settingsTopic}
      fileOpen={workspace.settingsFileOpen}
      setFileOpen={workspace.setSettingsFileOpen}
    />
  ) : (
    <WorkspaceView />
  );
}
type InstallationState = "docker" | "off" | "kubernetes" | "forbidden";
function installation(
  c: Connection,
  state: InstallationState,
  delayMs: number,
) {
  const answered = () => new Promise((resolve) => setTimeout(resolve, delayMs));
  let running = state === "docker";
  let cached = true;
  const refuse = () => {
    if (state === "forbidden")
      throw new ConnectError(
        "only an administrator of this hub may use its installation",
        Code.PermissionDenied,
      );
    if (state === "kubernetes")
      throw new ConnectError(
        "the shared Docker engine is not available on Kubernetes",
        Code.FailedPrecondition,
      );
  };
  c.installation.version = async () => {
    if (delayMs) await answered();
    if (state === "forbidden") refuse();
    return create(InstallationVersionSchema, {
      version: "v0.4.0-12-g1a2b3c4d",
      revision: "1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d",
      channel: "edge",
      projectBackend: state === "kubernetes" ? "kubernetes" : "docker",
    });
  };
  const models = new Map([["codex", "demo-model"]]);
  const modelDefaults = async () => {
    if (state === "forbidden") refuse();
    return create(InstallationModelDefaultsSchema, {
      items: [...models].map(([agent, model]) => ({ agent, model })),
    });
  };
  c.installation.modelDefaults = modelDefaults;
  c.installation.saveModelDefault = async ({ agent = "", model = "" }) => {
    if (model) models.set(agent, model);
    else models.delete(agent);
    return modelDefaults();
  };
  c.installation.engine = async () => {
    refuse();
    return create(EngineInfoSchema, {
      mode: state === "off" ? EngineMode.OFF : EngineMode.DIND,
      state: running ? "running" : "not running",
      health: running ? "healthy" : "",
      image: "docker:28-dind",
      configuredImage: "docker:29-dind",
      buildCache: running ? (cached ? "4.2GB" : "0B") : "",
      reclaimable: running ? (cached ? "3.1GB" : "0B") : "",
    });
  };
  c.installation.startEngine = async () => {
    running = true;
    return create(EngineReplySchema);
  };
  c.installation.stopEngine = async () => {
    running = false;
    return create(EngineReplySchema);
  };
  c.installation.pruneEngine = async () => {
    cached = false;
    return create(EngineReplySchema, {
      status: "ID  SIZE\nabc  3.1GB\nTotal reclaimed space: 3.1GB",
    });
  };
}
function Preview({
  topic = "general",
  state = "docker",
  delayMs = 0,
}: {
  topic?:
    | "general"
    | "editor"
    | "auxiliary"
    | "skill"
    | "mcp"
    | "record"
    | "installation"
    | "connection";
  state?: InstallationState;
  delayMs?: number;
}) {
  const [fixture] = useState(() => {
    const fixture = projectFixture(false, false, 0);
    const { c, projects } = fixture;
    let auxiliary = create(AgentProfilesSchema);
    installation(c, state, delayMs);
    c.installation.agents = async () => auxiliary;
    c.installation.saveAgents = async (request) =>
      (auxiliary = create(AgentProfilesSchema, {
        account: request.account,
        profiles: request.profiles,
      }));
    skillFixture(c, projects[0]!);
    mcpFixture(c);
    recordsFixture(c);
    const idle = (signal?: AbortSignal) =>
      new Promise<void>((resolve) => {
        if (signal?.aborted) resolve();
        else signal?.addEventListener("abort", () => resolve(), { once: true });
      });
    c.projects.list = async () =>
      create(ProjectListResponseSchema, { items: projects });
    c.projects.watch = async function* (_request, options) {
      yield create(ProjectWatchResponseSchema, {
        items: projects.map((value) => ({ id: value.id, value })),
        snapshotComplete: true,
      });
      await idle(options?.signal);
    };
    c.sessions.list = async () => create(SessionListResponseSchema);
    c.sessions.watch = async function* (_request, options) {
      yield create(SessionWatchResponseSchema, { snapshotComplete: true });
      await idle(options?.signal);
    };
    return fixture;
  });
  useEffect(() => () => fixture.c.dispose(), [fixture]);
  const [router] = useState(() =>
    createWorkspaceRouter(
      {
        shell: ({ children }) => (
          <Workspace connection={fixture.c} logout={async () => {}}>
            {children}
          </Workspace>
        ),
        view: PreviewView,
      },
      createMemoryHistory({ initialEntries: [`/setting/${topic}`] }),
    ),
  );
  return (
    <LocaleProvider>
      <Provider app={fixture.c}>
        <RouterProvider router={router} />
      </Provider>
    </LocaleProvider>
  );
}
const meta = {
  title: "Pages/Settings",
  component: Preview,
  tags: ["autodocs"],
  parameters: {
    layout: "fullscreen",
    docs: {
      description: {
        component:
          "The full workspace with all settings on one scrollable page. Appearance groups Language and Theme; choosing a language loads its pack and applies it immediately. Section headings use a thin weight while setting labels retain their stronger emphasis. Panels stay centered while text navigation floats to their left, falling back to a toolbar dropdown when it cannot fit. Scrolling highlights the current category. Wider viewports dock the JSON editor beside the form; smaller viewports use its toolbar toggle. Logs opens from the Profile menu.",
      },
    },
  },
} satisfies Meta<typeof Preview>;
export default meta;
type Story = StoryObj<typeof meta>;
export const General: Story = {};
export const Editor: Story = { args: { topic: "editor" } };
export const Skills: Story = { args: { topic: "skill" } };
export const McpServers: Story = { args: { topic: "mcp" } };
export const SessionRecords: Story = { args: { topic: "record" } };
export const Installation: Story = { args: { topic: "installation" } };
export const InstallationArrivesLate: Story = { args: { delayMs: 700 } };
export const InstallationEngineOff: Story = {
  args: { topic: "installation", state: "off" },
};
export const InstallationKubernetes: Story = {
  args: { topic: "installation", state: "kubernetes" },
};
export const InstallationForbidden: Story = {
  args: { topic: "installation", state: "forbidden" },
};
export const Connections: Story = { args: { topic: "connection" } };
