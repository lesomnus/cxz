import { createMemoryHistory } from "@tanstack/react-router";
import { expect, test } from "vitest";
import { createWorkspaceRouter } from "./router";

test("the entry route opens the combined session list", async () => {
  const history = createMemoryHistory({ initialEntries: ["/"] });
  const router = createWorkspaceRouter(
    {
      shell: () => null,
      view: () => null,
      loadConnections: async () => [
        { alias: "local", handle: "@local", baseUrl: "", primary: false },
        { alias: "west", handle: "@west", baseUrl: "", primary: true },
      ],
    },
    history,
  );
  try {
    await router.load();
    const result = router._serverResult;
    expect(result?.type).toBe("redirect");
    if (result?.type === "redirect")
      expect(result.redirect.headers.get("Location")).toBe("/session");
  } finally {
    history.destroy();
  }
});

test("logs can open even if the gateway cannot list connections", async () => {
  const history = createMemoryHistory({ initialEntries: ["/log"] });
  const router = createWorkspaceRouter(
    {
      shell: () => null,
      view: () => null,
      loadConnections: async () => {
        throw new Error("offline");
      },
    },
    history,
  );
  try {
    await router.load();
    expect(router.state.matches.at(-1)?.staticData.resource).toBe("logs");
  } finally {
    history.destroy();
  }
});

const project = "00000000-0000-8000-8007-000000000001";

test.each([
  ["/setting/auxiliary", "auxiliary"],
  ["/setting/skill", "skills"],
  ["/setting/mcp", "mcp"],
  ["/setting/record", "records"],
  ["/setting/installation", "installation"],
])("%s is a settings topic", async (path, topic) => {
  const history = createMemoryHistory({ initialEntries: [path] });
  const router = createWorkspaceRouter(
    { shell: () => null, view: () => null },
    history,
  );
  try {
    await router.load();
    expect(router.state.matches.at(-1)?.staticData).toMatchObject({
      resource: "settings",
      settingsTopic: topic,
    });
  } finally {
    history.destroy();
  }
});
const memory = "00000000-0000-8000-8007-000000000200";
test.each([
  ["/errors", "errors", {}],
  [`/project/${project}/memory`, "memory", { projectId: project }],
  [
    `/project/${project}/memory/${memory}`,
    "memory",
    { projectId: project, memoryId: memory },
  ],
  [`/project/${project}`, "projects", { projectId: project }],
  ["/project/oak/memory", "memory", { projectId: "oak" }],
  [
    `/project/oak/memory/${memory}`,
    "memory",
    { projectId: "oak", memoryId: memory },
  ],
])(
  "project and Memory routes remain distinct: %s",
  async (path, resource, params) => {
    const history = createMemoryHistory({ initialEntries: [path] });
    const router = createWorkspaceRouter(
      { shell: () => null, view: () => null },
      history,
    );
    try {
      await router.load();
      expect(router.state.matches.at(-1)?.staticData.resource).toBe(resource);
      expect(router.state.matches.at(-1)?.params).toMatchObject(params);
      expect(router.state.location.pathname).toBe(path);
    } finally {
      history.destroy();
    }
  },
);
test.each([
  "/c/@local/memory",
  `/c/@local/memory?project=${project}`,
  `/memory?project=${project}`,
])("removed Memory addresses are not redirected: %s", async (path) => {
  const history = createMemoryHistory({ initialEntries: [path] });
  const router = createWorkspaceRouter(
    { shell: () => null, view: () => null },
    history,
  );
  try {
    await router.load();
    expect(router.state.location.href).toBe(path);
    expect(router.state.matches.at(-1)?.staticData.resource).toBe("not-found");
  } finally {
    history.destroy();
  }
});

test.each([
  ["/project/cxz/task", { projectId: "cxz" }],
  ["/project/cxz/task/fix-login", { projectId: "cxz", taskId: "fix-login" }],
  [
    `/project/${project}/task/${memory}`,
    { projectId: project, taskId: memory },
  ],
])(
  "Task addresses keep project and task references in the path: %s",
  async (path, params) => {
    const history = createMemoryHistory({ initialEntries: [path] });
    const router = createWorkspaceRouter(
      { shell: () => null, view: () => null },
      history,
    );
    try {
      await router.load();
      expect(router.state.matches.at(-1)?.staticData.resource).toBe("tasks");
      expect(router.state.matches.at(-1)?.params).toMatchObject(params);
      expect(router.state.location.pathname).toBe(path);
    } finally {
      history.destroy();
    }
  },
);

test("unrecognized search parameters do not filter the errors list", async () => {
  const history = createMemoryHistory({
    initialEntries: ["/errors?tab=history"],
  });
  const router = createWorkspaceRouter(
    { shell: () => null, view: () => null },
    history,
  );
  try {
    await router.load();
    expect(router.state.matches.at(-1)?.staticData.resource).toBe("errors");
    expect(router.state.location.href).toBe("/errors?tab=history");
  } finally {
    history.destroy();
  }
});

test.each([
  "/activity",
  "/sessions/oak",
  "/projects",
  "/accounts",
  "/tasks",
  "/settings/connections",
  "/setting/logs",
  "/auxiliary",
  "/settings/auxiliary",
  "/c/@west/session/oak",
  `/c/${project}/project/cxz/task/fix-login`,
])("retired paths stay unrecognized: %s", async (path) => {
  const history = createMemoryHistory({ initialEntries: [path] });
  const router = createWorkspaceRouter(
    { shell: () => null, view: () => null },
    history,
  );
  try {
    await router.load();
    expect(router.state.location.pathname).toBe(path);
    expect(router.state.matches.at(-1)?.staticData.resource).toBe("not-found");
  } finally {
    history.destroy();
  }
});

test.each([
  [
    "/session/oak?conn=%40west&seq=18446744073709551615",
    "sessions",
    { sessionId: "oak" },
  ],
  ["/task", "tasks", {}],
  ["/task/fix-login", "tasks", { taskId: "fix-login" }],
  [
    "/project/cxz/task/fix-login?assignee=oak&run=one",
    "tasks",
    { projectId: "cxz", taskId: "fix-login" },
  ],
])(
  "current deep links are used as written: %s",
  async (path, resource, params) => {
    const history = createMemoryHistory({ initialEntries: [path] });
    const router = createWorkspaceRouter(
      { shell: () => null, view: () => null },
      history,
    );
    try {
      await router.load();
      expect(router.state.location.href).toBe(path);
      expect(router.state.matches.at(-1)).toMatchObject({
        params,
        staticData: { resource },
      });
    } finally {
      history.destroy();
    }
  },
);
