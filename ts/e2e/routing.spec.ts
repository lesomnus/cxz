import { chooseSettingsTopic } from "../test-support/settings-navigation";
import { Buffer } from "node:buffer";
import { expect, test, devices } from "@playwright/test";
import { expectAPIError } from "../test-support/client-errors";

test.use({
  ...devices["Desktop Chrome"],
  viewport: { width: 1440, height: 1000 },
});
async function signIn(page: import("@playwright/test").Page) {
  await page.request.post("/auth/login", {
    headers: { Origin: "https://127.0.0.1:18081" },
    data: { token: "a".repeat(32) },
  });
}

test("direct routes, reload, browser history and new tabs preserve workspace navigation", async ({
  page,
  context,
}) => {
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await signIn(page);
  const response = await page.goto("/session/demo-chat");
  expect(response!.status()).toBe(200);
  const input = page.getByRole("textbox", { name: "Message", exact: true });
  await expect(input).toBeVisible();
  await input.fill("Draft across routes");
  const session = page.getByRole("link", { name: /demo-chat/ });
  await expect(session).toHaveAttribute("href", "/session/demo-chat");
  await expect(session).toHaveClass(/active/);
  await page.getByRole("button", { name: "Profile", exact: true }).click();
  await page.getByRole("menuitem", { name: "Settings", exact: true }).click();
  await expect(page).toHaveURL(/\/setting\/general$/);
  await chooseSettingsTopic(page, "Editor");
  // Topic navigation scrolls the shared page without inserting history entries.
  await expect(page).toHaveURL(/\/setting\/general$/);
  await page.goBack();
  await expect(input).toHaveValue("Draft across routes");
  await page.goForward();
  await expect(page).toHaveURL(/\/setting\/general$/);
  await page.getByRole("link", { name: "Sessions view", exact: true }).click();
  await expect(input).toHaveValue("Draft across routes");
  await page.reload();
  await expect(page).toHaveURL(/\/session\/demo-chat$/);
  await expect(input).toBeVisible();
  const popupPromise = context.waitForEvent("page");
  await session.click({ modifiers: ["Control"] });
  const popup = await popupPromise;
  await popup.waitForLoadState();
  await expect(popup).toHaveURL(/\/session\/demo-chat$/);
  await expect(
    popup.getByRole("textbox", { name: "Message", exact: true }),
  ).toBeVisible();
  await popup.close();
  const projectHeading = page
    .locator(".session-tree")
    .getByRole("button", { name: "Demo project", exact: true });
  await projectHeading.click();
  await expect(projectHeading).toHaveAttribute("aria-expanded", "false");
  await expect(session).toBeVisible();
  await expect(page).toHaveURL(/\/session\/demo-chat$/);
  await projectHeading.dblclick();
  await expect(page).toHaveURL(/\/project\/demo$/);
  // Row selection keeps the project dashboard open.
  const workspace = page.getByRole("main", { name: "Project workspace" });
  await expect(workspace).toBeVisible();
  await expect(
    workspace.getByRole("combobox", { name: "Select project", exact: true }),
  ).toHaveText("Demo project");
  await workspace
    .getByRole("region", { name: "Session list", exact: true })
    .locator("tbody tr")
    .first()
    .getByRole("checkbox")
    .click();
  await expect(page).toHaveURL(/\/project\/demo$/);
  await expect(
    workspace.getByRole("checkbox", {
      name: "Select all sessions",
      exact: true,
    }),
  ).toBeChecked();
  await page.getByRole("link", { name: "Sessions view", exact: true }).click();
  await expect(page).toHaveURL(/\/session\/demo-chat$/);
  await page.getByRole("button", { name: "Session panel options" }).click();
  await page
    .getByRole("menuitem", { name: "Disable project collapse" })
    .click();
  await expect(session).toBeVisible();
  await projectHeading.dblclick();
  await expect(page).toHaveURL(/\/project\/demo$/);
  expect(errors).toEqual([]);
});

test("a deep link survives sign-in, redirects and unknown routes stay navigable", async ({
  page,
}) => {
  await page.goto("/setting/editor");
  await page.getByLabel("Web access token").fill("a".repeat(32));
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  await expect(page).toHaveURL(/\/setting\/editor$/);
  await expect(
    page.getByRole("heading", { name: "Editor", exact: true }),
  ).toBeVisible();
  await page.reload();
  await expect(
    page.getByRole("heading", { name: "Editor", exact: true }),
  ).toBeVisible();
  await page.goto("/setting");
  await expect(page).toHaveURL(/\/setting\/general$/);
  await page.goto("/");
  await expect(page).toHaveURL(/\/session$/);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/unknown/page");
  await expect(
    page.getByRole("heading", { name: "Page not found" }),
  ).toBeVisible();
  await page.getByRole("link", { name: "Back to sessions" }).click();
  await expect(page).toHaveURL(/\/session$/);
  expect((await page.request.get("/assets/missing.js")).status()).toBe(404);
  expect((await page.request.get("/auth/missing")).status()).toBe(404);
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.goto("/session/demo-chat");
  await page.getByRole("button", { name: "Profile", exact: true }).click();
  await page.getByRole("menuitem", { name: "Sign out", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "Connect", exact: true }),
  ).toBeVisible();
  await expect(page).toHaveURL(/\/session\/demo-chat$/);
});

test("the session panel keeps the open stopped session and its project visible", async ({
  page,
}) => {
  await signIn(page);
  await page.addInitScript(() =>
    localStorage.setItem(
      "settings",
      JSON.stringify({ "session.panel.hideStopped": true }),
    ),
  );
  const id = (byte: number) => Buffer.alloc(16, byte).toString("base64");
  const projects = [
    {
      id: id(1),
      alias: "paused-project",
      name: "Paused project",
      status: { containerState: "CONTAINER_STATE_STOPPED" },
    },
    {
      id: id(2),
      alias: "running-project",
      name: "Running project",
      status: { containerState: "CONTAINER_STATE_RUNNING" },
    },
  ];
  const sessions = [
    { alias: "open-stopped", state: "stopped", project: projects[0] },
    { alias: "other-paused", state: "idle", project: projects[0] },
    { alias: "other-stopped", state: "stopped", project: projects[1] },
    { alias: "open-running", state: "idle", project: projects[1] },
  ].map(({ alias, state, project }, index) => ({
    id: id(index + 3),
    alias,
    runtimeId: alias,
    agent: "codex",
    project,
    status: { state },
  }));
  await page.route("**/cxz.ProjectService/List", (route) =>
    route.fulfill({ json: { items: projects } }),
  );
  await page.route("**/cxz.SessionService/List", (route) =>
    route.fulfill({ json: { items: sessions } }),
  );
  await page.route("**/cxz.ProjectService/Watch", () => {});
  await page.route("**/cxz.SessionService/Watch", () => {});
  await page.goto("/session/open-stopped");
  const panel = page.getByRole("complementary", { name: "Session list" });
  const paused = panel.getByRole("region", { name: "Paused project" });
  const running = panel.getByRole("region", { name: "Running project" });
  await expect(
    paused.getByRole("link", { name: /open-stopped/ }),
  ).toHaveAttribute("aria-current", "page");
  await expect(paused.getByRole("link")).toHaveCount(1);
  const next = running.getByRole("link", { name: /open-running/ });
  await expect(next).toBeVisible();
  await expect(running.getByRole("link")).toHaveCount(1);
  await next.click();
  await expect(page).toHaveURL(/\/session\/open-running$/);
  await expect(paused).toHaveCount(0);
  await expect(running.getByRole("link")).toHaveCount(1);
});

test("profile sign out failures stay visible and can be retried", async ({
  page,
}) => {
  await signIn(page);
  await page.goto("/account");
  await page.route("**/auth/logout", (route) => route.fulfill({ status: 500 }));
  const profile = page.getByRole("button", { name: "Profile", exact: true });
  await profile.click();
  await page.getByRole("menuitem", { name: "Sign out", exact: true }).click();
  await expectAPIError(page, "Sign out failed");
  await page.unroute("**/auth/logout");
  await profile.click();
  await page.getByRole("menuitem", { name: "Sign out", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "Connect", exact: true }),
  ).toBeVisible();
});

// A browser attached straight to one gateway has exactly one connection, and it
// is the one that served the page: there is nothing to pick and nothing to
// forget. See docs/plans/web-connections.md.
test("a direct connection is listed once, read-only, and reaches this installation", async ({
  page,
}) => {
  // Count what listing costs, because the row rendering correctly is not the
  // same as the page having finished: the connections tab used to rebuild its
  // client on every render and re-list on every answer, so it rendered exactly
  // this row -- and passed this test -- while spinning the tab into a freeze.
  // Every list reads this key. See cxz#230.
  await page.addInitScript(() => {
    const w = window as unknown as { __reads: number };
    w.__reads = 0;
    const read = Storage.prototype.getItem;
    Storage.prototype.getItem = function (key: string) {
      if (key === "cxz.connections") w.__reads++;
      return read.call(this, key);
    };
  });
  await signIn(page);
  await page.goto("/setting/connection");
  await expect(
    page.getByRole("heading", { name: "Connections", exact: true }),
  ).toBeVisible();
  const reads = () =>
    page.evaluate(() => (window as unknown as { __reads: number }).__reads);
  const rows = page.locator(".connection-list tbody tr");
  await expect(rows).toHaveCount(1);
  await expect(rows.first()).toHaveAttribute("data-read-only", "true");
  await expect(rows.first()).toContainText("default");
  await expect(rows.first()).toContainText("served this page");
  await expect(rows.first()).toContainText(new URL(page.url()).origin);
  // Nothing in the page offers to remove or edit it.
  await expect(
    page.getByRole("button", { name: /forget|remove|delete/i }),
  ).toHaveCount(0);
  // An open tab that has answered is done asking. A page that is looping reads
  // this thousands of times in half a second, so the assertion is that the
  // second sample equals the first rather than any particular budget.
  const settled = await reads();
  await page.waitForTimeout(500);
  expect(await reads()).toBe(settled);
});

test("alias and UUID URLs open the same session and preserve its draft", async ({
  page,
}) => {
  await signIn(page);
  await page.goto("/session/demo-chat");
  const input = page.getByRole("textbox", { name: "Message", exact: true });
  await input.fill("Same session, two readable locators");
  const response = await page.request.post("/cxz.SessionService/Get", {
    headers: {
      Origin: "https://127.0.0.1:18081",
      "Connect-Protocol-Version": "1",
    },
    data: { ref: { alias: "demo-chat" } },
  });
  expect(response.ok(), await response.text()).toBe(true);
  const fromWire = (id: string) =>
    Buffer.from(id, "base64")
      .toString("hex")
      .replace(/^(\w{8})(\w{4})(\w{4})(\w{4})(\w{12})$/, "$1-$2-$3-$4-$5");
  const id = fromWire((await response.json()).id);
  const catalog = await page.request.post("/cxz.ConnectionService/List", {
    headers: { Origin: "https://127.0.0.1:18081" },
    data: {},
  });
  expect(catalog.ok(), await catalog.text()).toBe(true);
  const connection = fromWire((await catalog.json()).items[0].id);
  await page.goto(`/c/${connection}/session/${id}`);
  await expect(input).toHaveValue("Same session, two readable locators");
  await expect(page).toHaveURL(
    new RegExp(`/session/${id}\\?conn=${connection}$`),
  );
  const link = page.getByRole("link", { name: /demo-chat/ });
  await expect(link).toHaveClass(/active/);
  await expect(link).toHaveAttribute("href", "/session/demo-chat");
  await link.click();
  await expect(input).toHaveValue("Same session, two readable locators");
});

test("legacy bookmarks redirect to singular scoped routes without losing conversation position", async ({
  page,
}) => {
  await signIn(page);
  await page.goto("/sessions/session?seq=2");
  await expect(page).toHaveURL(/\/session\/demo-chat\?seq=2$/);
  await expect(
    page.getByRole("textbox", { name: "Message", exact: true }),
  ).toBeVisible();
  await page.goto("/sessions/session?seq=%222%22");
  await expect(page).toHaveURL(/\/session\/demo-chat\?seq=2$/);
  await page.goto("/projects?project=demo");
  await expect(page).toHaveURL(/\/project\/demo$/);
  await expect(
    page.getByRole("combobox", { name: "Select project", exact: true }),
  ).toHaveText("Demo project");
  await page.goto("/settings/connections");
  await expect(page).toHaveURL(/\/setting\/connection$/);
  await expect(
    page.getByRole("heading", { name: "Connections", exact: true }),
  ).toBeVisible();
});

for (const handle of ["@other", "_", "00000000-0000-4000-8000-000000000001"])
  test(`unavailable connection ${handle} never opens a local session`, async ({
    page,
  }) => {
    await signIn(page);
    await page.goto(`/c/${handle}/session/demo-chat`);
    await expect(
      page.getByRole("heading", { name: "Page not found", exact: true }),
    ).toBeVisible();
    await expect(
      page.getByText("This connection is unavailable.", { exact: false }),
    ).toBeVisible();
    await expect(
      page.getByRole("textbox", { name: "Message", exact: true }),
    ).toHaveCount(0);
  });

test("client logs are reachable from Profile and without an authenticated or reachable Manager", async ({
  page,
}) => {
  await signIn(page);
  await page.goto("/setting/general");
  await page.getByRole("button", { name: "Profile", exact: true }).click();
  await page.getByRole("menuitem", { name: "Logs", exact: true }).click();
  await expect(page).toHaveURL(/\/log$/);
  await expect(
    page.getByRole("main", { name: "Logs", exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Profile", exact: true }).click();
  await page.getByRole("menuitem", { name: "Sign out", exact: true }).click();
  // Client-local diagnostics remain readable after signing out.
  await expect(
    page.getByRole("main", { name: "Logs", exact: true }),
  ).toBeVisible();
  await page
    .getByRole("link", { name: "Back to sessions", exact: true })
    .click();
  await expect(
    page.getByRole("button", { name: "Connect", exact: true }),
  ).toBeVisible();
  await page.getByRole("link", { name: "Logs", exact: true }).click();
  await expect(
    page.getByRole("main", { name: "Logs", exact: true }),
  ).toBeVisible();
  await page.route("**/auth/status", (route) => route.abort());
  await page.reload();
  await expect(
    page.getByRole("main", { name: "Logs", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("table", { name: "Client logs", exact: true }),
  ).toContainText("Cannot reach cxz");
  await page.goto("/settings/logs");
  await expect(page).toHaveURL(/\/log$/);
});

test("a connection that is not attached is waited for, not reported as an error", async ({
  page,
}) => {
  await signIn(page);
  await page.clock.install();
  const remote = "/c/@west";
  // The hub's answers for a connection it could not reach, and then the
  // connection itself once its gateway has dialed in.
  let answer: { status: number; headers?: Record<string, string> } = {
    status: 503,
    headers: { "Cxz-Connection-State": "detached", "Retry-After": "2" },
  };
  let asked = 0;
  await page.route("**/cxz.ConnectionService/List", (route) =>
    route.fulfill({
      json: {
        items: [
          {
            name: "local",
            target: new URL(route.request().url()).origin,
            transport: "origin",
            isDefault: true,
          },
          { name: "west", target: "attach://west", transport: "gateway" },
        ],
      },
    }),
  );
  await page.route(`**${remote}/auth/status`, (route) => {
    asked++;
    return route.fulfill(answer);
  });
  await page.route(`**${remote}/cxz.*/**`, (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path.endsWith("/Watch") || path.endsWith("/Listen")) return;
    return route.fulfill({
      json: path.endsWith("/cxz.ProjectService/List")
        ? {
            items: [
              {
                id: Buffer.alloc(16, 7).toString("base64"),
                alias: "west-project",
                name: "West project",
                workspace: "/workspace",
              },
            ],
          }
        : {},
    });
  });

  const waiting = page.getByRole("status").filter({
    hasText: "not attached to the hub right now. It reconnects on its own",
  });
  await page.goto("/project?conn=%40west");
  await expect(waiting).toBeVisible();
  await expect(page.getByRole("alert")).toHaveCount(0);
  await expect(page.getByLabel("Web access token")).toHaveCount(0);
  await expect(page.getByText("Cannot reach cxz")).toHaveCount(0);

  // Another connection stays usable, and says what the missing one is doing.
  await page.getByRole("link", { name: "Back to sessions" }).click();
  await expect(page.getByRole("link", { name: /demo-chat/ })).toBeVisible();
  await page.goto("/setting/connection");
  await expect(
    page.locator(".connection-list tbody tr").filter({ hasText: "west" }),
  ).toContainText("not attached");

  // It is asked about again without anyone acting, and the page moves on.
  await page.goto("/project?conn=%40west");
  await expect(waiting).toBeVisible();
  const before = asked;
  await page.clock.runFor(2_100);
  await expect.poll(() => asked).toBe(before + 1);
  await expect(waiting).toBeVisible();
  answer = { status: 204 };
  await page.clock.runFor(4_100);
  await expect(page.getByRole("link", { name: /West project/ })).toBeVisible();
  await expect(waiting).toHaveCount(0);

  // A gateway the hub asked in vain is a failure, and waits for a person.
  answer = {
    status: 502,
    headers: { "Cxz-Connection-State": "unreachable" },
  };
  await page.goto("/project?conn=%40west");
  await expect(page.getByRole("alert")).toContainText(
    "The hub could not reach this connection's gateway.",
  );
  const unattended = asked;
  await page.clock.runFor(20_000);
  expect(asked).toBe(unattended);
  answer = { status: 204 };
  await page.getByRole("button", { name: "Retry", exact: true }).click();
  await expect(page.getByRole("link", { name: /West project/ })).toBeVisible();

  // Without the hub's word on it, a 503 is what it always was.
  answer = { status: 503 };
  await page.goto("/project?conn=%40west");
  await expect(
    page.getByRole("heading", { name: "Cannot reach cxz" }),
  ).toBeVisible();
});

test("losing the hub's session while waiting asks to sign in, and returns", async ({
  page,
}) => {
  await signIn(page);
  await page.clock.install();
  const remote = "/c/@west";
  const detached = {
    status: 503,
    headers: { "Cxz-Connection-State": "detached", "Retry-After": "2" },
  };
  let answer: { status: number; headers?: Record<string, string> } = detached;
  let asked = 0;
  await page.route("**/cxz.ConnectionService/List", (route) =>
    route.fulfill({
      json: {
        items: [
          {
            name: "local",
            target: new URL(route.request().url()).origin,
            transport: "origin",
            isDefault: true,
          },
          { name: "west", target: "attach://west", transport: "gateway" },
        ],
      },
    }),
  );
  await page.route(`**${remote}/auth/status`, (route) => {
    asked++;
    return route.fulfill(answer);
  });
  await page.route(`**${remote}/cxz.*/**`, (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path.endsWith("/Watch") || path.endsWith("/Listen")) return;
    return route.fulfill({ json: {} });
  });
  const waiting = page.getByRole("status").filter({
    hasText: "not attached to the hub right now. It reconnects on its own",
  });
  const token = page.getByLabel("Web access token");

  await page.goto("/project?conn=%40west");
  await expect(waiting).toBeVisible();

  // The hub forgets the browser: the real gateway drops its session, and says
  // so about every connection. Only the re-probe is there to notice.
  await page.context().clearCookies();
  answer = { status: 401 };
  await page.clock.runFor(2_100);
  await expect(token).toBeVisible();
  await expect(page.getByText("Cannot reach cxz")).toHaveCount(0);
  // Nothing left running puts the workspace back, or keeps asking.
  const before = asked;
  await page.clock.runFor(20_000);
  await expect(token).toBeVisible();
  expect(asked).toBe(before);

  answer = detached;
  await token.fill("a".repeat(32));
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  await expect(waiting).toBeVisible();
  await expect(page).toHaveURL(/\/project\?conn=%40west$/);

  answer = { status: 204 };
  await page.clock.runFor(2_100);
  await expect(waiting).toHaveCount(0);
  await expect(token).toHaveCount(0);
  await expect(page.getByText("@west", { exact: true })).toBeVisible();
});

test("project and session catalogs share the tab across connections", async ({
  page,
}) => {
  await signIn(page);
  await page.clock.install();
  const remote = "/c/@west";
  const ids = Buffer.alloc(16, 7).toString("base64");
  let projectReads = 0;
  let westVersionReads = 0;
  let pendingWestVersion: Promise<void> | undefined;
  let projectName = "West project";
  let alias = "demo";
  const project = () => ({
    id: ids,
    alias,
    name: projectName,
    workspace: "/workspace",
    status: { containerState: "CONTAINER_STATE_RUNNING" },
  });
  const createdSession = () => ({
    id: Buffer.alloc(16, 11).toString("base64"),
    alias: "west-created",
    runtimeId: "west-created",
    name: "Created on West",
    agent: "codex",
    project: project(),
  });
  await page.route("**/cxz.ConnectionService/List", (route) =>
    route.fulfill({
      json: {
        items: [
          {
            name: "local",
            target: new URL(route.request().url()).origin,
            transport: "origin",
            isDefault: true,
          },
          {
            name: "west",
            target: "https://west.example",
            transport: "gateway",
          },
        ],
      },
    }),
  );
  await page.route(`**${remote}/auth/status`, (route) =>
    route.fulfill({ status: 204 }),
  );
  await page.route(`**${remote}/cxz.*/**`, (route) => {
    const path = new URL(route.request().url()).pathname.slice(remote.length);
    if (path === "/cxz.ProjectService/List") {
      projectReads++;
      return route.fulfill({ json: { items: [project()] } });
    }
    if (path === "/cxz.ProjectService/Get")
      return route.fulfill({ json: project() });
    if (path === "/cxz.AuthBindingService/Add") {
      expect(route.request().postDataJSON()).toMatchObject({
        project: { id: ids },
        account: { alias: "west-account" },
      });
      return route.fulfill({ json: { bindingId: "west-binding" } });
    }
    if (path === "/cxz.SessionService/Add") {
      expect(route.request().postDataJSON()).toMatchObject({
        name: "Created on West",
        project: { id: ids },
        account: { alias: "west-account" },
        authBinding: { bindingId: "west-binding" },
      });
      return route.fulfill({ json: createdSession() });
    }
    if (path === "/cxz.SessionService/Get")
      return route.fulfill({ json: createdSession() });
    if (path === "/cxz.AccountService/List")
      return route.fulfill({
        json: {
          items: [
            {
              id: Buffer.alloc(16, 10).toString("base64"),
              alias: "west-account",
              name: "West account",
              agent: "codex",
            },
          ],
        },
      });
    if (path === "/cxz.SessionService/List")
      return route.fulfill({
        json: {
          items: ["west-chat", "demo-chat"].map((alias, index) => ({
            id: Buffer.alloc(16, 8 + index).toString("base64"),
            alias,
            name: index === 0 ? "West chat" : "West duplicate",
            runtimeId: alias,
            agent: "codex",
            project: project(),
          })),
        },
      });
    // A settled inventory can stay silent until its next update.
    if (path.endsWith("/Watch") || path.endsWith("/Listen")) return;
    return route.fulfill({ json: {} });
  });
  await page.route("**/cxz.InstallationService/Version", async (route) => {
    const west = new URL(route.request().url()).pathname.startsWith(
      `${remote}/`,
    );
    if (west) {
      westVersionReads++;
      await pendingWestVersion;
    }
    return route.fulfill({
      json: { projectBackend: west ? "kubernetes" : "docker" },
    });
  });

  await page.goto("/session");
  await expect(page.getByRole("link", { name: /West chat/ })).toHaveAttribute(
    "href",
    "/session/west-chat",
  );
  await expect(
    page.getByRole("link", { name: /West duplicate/ }),
  ).toHaveAttribute("href", "/session/demo-chat?conn=%40west");
  await expect(
    page
      .getByRole("link", { name: /demo-chat/ })
      .filter({ hasNotText: "West duplicate" }),
  ).toHaveAttribute("href", "/session/demo-chat?conn=%40local");
  await page.getByRole("link", { name: "Projects view", exact: true }).click();
  await expect(
    page.getByRole("link", { name: /West project/ }),
  ).toHaveAttribute("href", "/project/demo?conn=%40west");
  await expect(
    page.getByRole("link", { name: /Demo project/ }),
  ).toHaveAttribute("href", "/project/demo?conn=%40local");
  await page.getByRole("link", { name: /West project/ }).click();
  await expect(
    page.getByRole("combobox", { name: "Select project" }),
  ).toHaveText("West project");
  await page.getByRole("link", { name: "Projects view", exact: true }).click();
  await expect(page.getByRole("link", { name: /Demo project/ })).toBeVisible();
  expect(projectReads).toBe(1);
  expect(westVersionReads).toBe(1);

  projectName = "West updated";
  await page.clock.fastForward(6 * 60_000);
  await expect(page.getByRole("link", { name: /West updated/ })).toBeVisible();
  expect(projectReads).toBe(2);
  expect(westVersionReads).toBe(1);

  await page.goto("/project/demo");
  await expect(
    page.getByRole("combobox", { name: "Select project" }),
  ).toHaveText("Demo project");
  await page.goto("/project/demo?conn=%40west");
  await expect(
    page.getByRole("combobox", { name: "Select project" }),
  ).toHaveText("West updated");
  await page.goto("/project/demo?connection=%40west");
  await expect(
    page.getByRole("combobox", { name: "Select project" }),
  ).toHaveText("West updated");
  alias = "west-demo";
  await page.goto("/project/west-demo");
  await expect(
    page.getByRole("combobox", { name: "Select project" }),
  ).toHaveText("West updated");
  await page.goto("/account/west-account");
  await expect(
    page.getByRole("article", { name: "West account" }),
  ).toBeVisible();

  const previousVersionReads = westVersionReads;
  let releaseVersion!: () => void;
  pendingWestVersion = new Promise<void>((resolve) => {
    releaseVersion = resolve;
  });
  await page.goto("/session/demo-chat?conn=%40local");
  const panel = page.getByRole("complementary", { name: "Session list" });
  const filter = panel.getByRole("combobox", { name: "Connection" });
  const localChat = panel.getByRole("link", {
    name: "demo-chat",
    exact: false,
  });
  const westChat = panel.getByRole("link", { name: /West chat/ });
  await expect(filter).toHaveText("All");
  await expect(filter.getByText("All", { exact: true })).toHaveCSS(
    "font-family",
    /monospace/,
  );
  await expect(panel.getByText("west", { exact: true })).toBeVisible();
  const plugIcon = filter.locator('[data-icon="plug"]');
  await expect(plugIcon).toBeVisible();
  await expect(
    localChat.filter({ hasNotText: "West duplicate" }),
  ).toBeVisible();
  await expect(westChat).toBeVisible();
  const localOption = page.getByRole("option", { name: "local", exact: true });
  const westOption = page.getByRole("option", { name: "west", exact: true });
  try {
    await expect.poll(() => westVersionReads).toBe(previousVersionReads + 1);
    await filter.click();
    await expect(
      westOption.locator("[data-connection-icon-pending]"),
    ).toBeVisible();
    await expect(
      westOption.locator('[data-icon="connection-gateway"]'),
    ).toHaveCount(0);
  } finally {
    releaseVersion();
  }
  await expect(westOption.getByText("west", { exact: true })).toHaveCSS(
    "font-family",
    /monospace/,
  );
  await expect(
    localOption.locator('[data-icon="connection-docker"]'),
  ).toBeVisible();
  await expect(
    westOption.locator('[data-icon="connection-kubernetes"]'),
  ).toBeVisible();
  await westOption.click();
  await expect(filter).toHaveText("west");
  await expect(plugIcon).toBeVisible();
  await expect(
    localChat.filter({ hasNotText: "West duplicate" }),
  ).toHaveAttribute("aria-current", "page");
  await expect(westChat).toBeVisible();
  await expect(page).toHaveURL(/\/session\/demo-chat\?conn=%40local$/);
  await expect(
    page.getByRole("textbox", { name: "Message", exact: true }),
  ).toBeVisible();
  await filter.click();
  await expect(
    westOption.locator('[data-icon="connection-kubernetes"]'),
  ).toBeVisible();
  expect(westVersionReads).toBe(previousVersionReads + 1);
  await page.getByRole("option", { name: "All", exact: true }).click();
  await expect(
    localChat.filter({ hasNotText: "West duplicate" }),
  ).toBeVisible();

  await filter.click();
  await westOption.click();
  await panel.getByRole("button", { name: "Session panel options" }).click();
  await page
    .getByRole("menuitem", { name: "Add session", exact: true })
    .click();
  const create = page.getByRole("dialog", { name: "Add session", exact: true });
  const connectionSelect = create.getByRole("combobox", { name: "Connection" });
  const projectSelect = create.getByRole("combobox", { name: "Project" });
  const accountSelect = create.getByRole("combobox", { name: "Account" });
  const title = create.getByRole("textbox", { name: "Title" });
  const confirm = create.getByRole("button", { name: "Confirm", exact: true });
  await expect(connectionSelect).toHaveText("west");
  await expect(
    connectionSelect.locator('[data-icon="connection-kubernetes"]'),
  ).toBeVisible();
  await expect(projectSelect).toHaveText("West updated");
  const marks = create.locator("[data-form-required]");
  await expect(marks).toHaveCount(3);
  await expect(marks.first()).toHaveCSS("color", "rgb(153, 52, 62)");
  await expect(
    create
      .getByText("Connection", { exact: true })
      .filter({ has: page.locator("[data-form-required]") }),
  ).toBeVisible();
  await expect(create.locator(".card-heading")).toHaveCSS("height", "24px");
  await expect(
    create.getByRole("button", { name: "Close", exact: true }),
  ).toHaveCSS("width", "40px");
  await title.fill("Created on West");
  await accountSelect.click();
  await page.getByRole("option", { name: "West account west-account" }).click();
  await expect(confirm).toBeEnabled();
  await connectionSelect.click();
  await localOption.click();
  await expect(projectSelect).toHaveText("Demo project");
  await expect(accountSelect).toContainText("Choose an account");
  await expect(confirm).toBeDisabled();
  await expect(title).toHaveValue("Created on West");
  await connectionSelect.click();
  await westOption.click();
  await accountSelect.click();
  await page.getByRole("option", { name: "West account west-account" }).click();
  const created = page.waitForResponse(
    (response) =>
      new URL(response.url()).pathname === `${remote}/cxz.SessionService/Add` &&
      response.ok(),
  );
  await confirm.click();
  await created;
  await expect(page).toHaveURL(/\/session\/west-created$/);
  await expect(localChat.filter({ hasNotText: "West duplicate" })).toHaveCount(
    0,
  );
  expect(westVersionReads).toBe(previousVersionReads + 1);
});
