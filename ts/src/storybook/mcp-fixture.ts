import { create } from "@bufbuild/protobuf";
import {
  McpConnectionListSchema,
  McpKind,
  McpServerListSchema,
} from "#gen/cxz/mcp_pb";
import { SessionMcpLogsReplySchema } from "#gen/cxz/session_svc_pb";
import type { Connection } from "#src/shared/api/connection.ts";

/** Servers of each kind, and a session that started before one was added. */
export function mcpFixture(c: Connection) {
  const list = create(McpServerListSchema, {
    keeps: true,
    entries: [
      {
        id: "cxz_tasks",
        server: { name: "cxz tasks", kind: McpKind.BUILTIN, enabled: true },
        effective: true,
      },
      {
        id: "playwright",
        server: {
          name: "Playwright",
          kind: McpKind.STDIO,
          command: "npx",
          args: ["-y", "@playwright/mcp@0.0.41", "--headless"],
        },
        override: true,
        effective: true,
        envKeys: ["PLAYWRIGHT_BROWSERS_PATH"],
      },
      {
        id: "issues",
        server: {
          name: "Issue tracker",
          kind: McpKind.HTTP,
          enabled: true,
          url: "https://issues.example/mcp",
        },
        effective: true,
        headerKeys: ["Authorization"],
      },
    ],
  });
  c.mcpServers.list = async () => list;
  c.mcpServers.setDefault = async (request) => {
    const entry = list.entries.find(({ id }) => id === request.id);
    if (entry?.server) entry.server.enabled = !!request.enabled;
    return list;
  };
  c.mcpConnections.list = async () =>
    create(McpConnectionListSchema, {
      connections: [
        {
          session: "session-1",
          title: "Review the release checklist",
          pending: true,
          servers: { cxz_tasks: "connected", issues: "agent-managed HTTP" },
        },
        {
          session: "session-2",
          title: "Browser tests",
          servers: {
            cxz_tasks: "connected",
            issues: "agent-managed HTTP",
            playwright: "failed",
          },
        },
      ],
    });
  c.sessions.mcpLogs = async () =>
    create(SessionMcpLogsReplySchema, {
      text: "npm error code ENOTFOUND\nnpm error network request failed\n",
    });
}
