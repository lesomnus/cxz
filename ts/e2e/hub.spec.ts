import { Buffer } from "node:buffer";
import {
  devices,
  expect,
  type Page,
  type Request,
  type Route,
  test,
} from "@playwright/test";

test.use({
  ...devices["Desktop Chrome"],
  viewport: { width: 1440, height: 1000 },
});

type User = { id: string; email: string; name: string; admin: boolean };
type Node = {
  id: string;
  name: string;
  owner: User;
  state: "pending" | "attached" | "detached" | "suspended";
  joined?: number;
};
const alice: User = {
  id: "00000000-0000-8000-8000-0000000000a1",
  email: "alice@example.com",
  name: "Alice",
  admin: false,
};
const root: User = {
  id: "00000000-0000-8000-8000-0000000000ff",
  email: "",
  name: "",
  admin: true,
};
const wire = (id: string) =>
  Buffer.from(id.replaceAll("-", ""), "hex").toString("base64");
const date = (n: number) =>
  new Date(Date.UTC(2026, 0, 1, 0, 0, n)).toISOString();

/** A hub of several people, answered from here. The page's files are real. */
class Hub {
  user?: User;
  nodes: Node[] = [];
  methods = { token: true, oidc: true };
  /** Whether it is of a version that has access tokens. */
  accessTokens = true;
  /** What /hub/updates lists; undefined for a hub that is older than it. */
  updates?: object[] = [];
  /** What was asked of the hub's own installation. */
  readonly installation: string[] = [];
  readonly tokens: string[] = [];
  /** What the hub answers for accounts; one from before them does not know it. */
  accounts: object | undefined = { accounts: [], nodes: [] };
  /** What was asked of an account. */
  readonly decided: string[] = [];
  /** Subscriptions, which stay open until what they are for is taken away. */
  private readonly watches: { node?: Node; route: Route }[] = [];
  private made = 0;

  /** As the hub does it: what is open for the node ends with it. */
  async remove(node: Node) {
    this.nodes = this.nodes.filter((other) => other !== node);
    await this.endWatches(node);
  }
  async signOut() {
    this.user = undefined;
    await this.endWatches();
  }
  private async endWatches(node?: Node) {
    for (const watch of this.watches.splice(0))
      if (node && watch.node !== node) this.watches.push(watch);
      else await watch.route.abort();
  }

  node(owner: User, name: string, state: Node["state"]) {
    const n = ++this.made;
    const node: Node = {
      id: `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`,
      name,
      owner,
      state,
      joined: state === "pending" ? undefined : n,
    };
    this.nodes.push(node);
    return node;
  }

  async serve(page: Page) {
    await page.route(
      (url) => /^\/(auth|hub|cxz\.|rpc-stream|c)(\/|[A-Z])/.test(url.pathname),
      (route) => this.answer(route),
    );
  }

  private answer(route: Route) {
    const request = route.request();
    const { pathname, searchParams, origin } = new URL(request.url());
    const { user } = this;
    const text = (status: number, body: string) =>
      route.fulfill({ status, contentType: "text/plain", body });
    if (request.isNavigationRequest()) return route.fallback();
    if (pathname === "/auth/methods")
      return route.fulfill({ json: this.methods });
    if (pathname === "/auth/login") {
      if (request.postDataJSON().token !== "good")
        return text(401, "invalid token");
      this.user = root;
      return route.fulfill({ status: 204 });
    }
    if (pathname === "/auth/logout") {
      this.user = undefined;
      return route.fulfill({ status: 204 });
    }
    if (pathname.endsWith("/cxz.ConnectionService/List"))
      return route.fulfill({ json: { items: this.list(origin) } });
    if (!user) return text(401, "sign in required");
    if (pathname === "/auth/status") return route.fulfill({ json: user });
    if (pathname.startsWith("/hub/nodes"))
      return this.manage(route, request, pathname, searchParams, user, text);
    if (pathname === "/hub/skills")
      return route.fulfill({ json: { skills: [], nodes: [] } });
    if (pathname.startsWith("/hub/accounts")) {
      if (!this.accounts) return text(404, "404 page not found");
      if (request.method() === "GET")
        return route.fulfill({ json: this.accounts });
      this.decided.push(`${pathname} ${request.postData()}`);
      return route.fulfill({ status: 204 });
    }
    if (pathname === "/hub/updates")
      return this.updates
        ? route.fulfill({ json: { nodes: this.updates } })
        : text(404, "404 page not found");
    if (pathname === "/hub/tokens")
      return this.accessTokens
        ? route.fulfill({ json: { tokens: [] } })
        : text(404, "404 page not found");
    const scoped = /^\/c\/([^/]+)(\/.*)$/.exec(pathname);
    if (scoped) {
      const node = this.nodes.find(
        (node) => node.id === scoped[1] && node.owner === user && node.joined,
      );
      if (!node) return text(403, "this connection is not yours");
      if (node.state === "detached")
        return route.fulfill({
          status: 503,
          headers: { "Cxz-Connection-State": "detached", "Retry-After": "2" },
        });
      if (/\/(Watch|Listen)$/.test(pathname)) {
        this.watches.push({ node, route });
        return;
      }
      return installation(route, scoped[2]!, node.name);
    }
    this.installation.push(pathname);
    return user.admin
      ? installation(route, pathname, "Hub")
      : text(403, "only an administrator of this hub may use its installation");
  }

  private list(target: string) {
    const { user } = this;
    return [
      {
        id: wire("00000000-0000-8000-8000-000000000001"),
        name: "local",
        target,
        transport: user?.admin ? "origin" : "hub",
        isDefault: true,
        readOnly: true,
      },
      ...this.nodes
        .filter((node) => user && node.owner === user && node.joined)
        .map((node) => ({
          id: wire(node.id),
          name: node.name,
          target: `attach://${node.id}`,
          transport: "gateway",
          readOnly: true,
        })),
    ];
  }

  private manage(
    route: Route,
    request: Request,
    pathname: string,
    query: URLSearchParams,
    user: User,
    text: (status: number, body: string) => Promise<void>,
  ) {
    const all = query.get("all") === "true";
    const view = (node: Node) => ({
      id: node.id,
      name: node.name,
      state: node.state,
      date_created: date(0),
      ...(node.joined && {
        date_joined: date(node.joined),
        date_last_attached: date(node.joined),
      }),
      ...(all && {
        owner: {
          id: node.owner.id,
          email: node.owner.email,
          ...(!node.owner.email && { name: node.owner.name }),
        },
      }),
    });
    const token = () => {
      const join_token = String(this.tokens.length + 1).repeat(64);
      this.tokens.push(join_token);
      return {
        join_token,
        expires: new Date(Date.now() + 15 * 60_000).toISOString(),
      };
    };
    const [, , , id, action] = pathname.split("/");
    if (!id && request.method() === "GET") {
      if (all && !user.admin) return text(403, "not an administrator");
      return route.fulfill({
        json: {
          nodes: this.nodes
            .filter((node) => all || node.owner === user)
            .map(view),
        },
      });
    }
    if (!id) {
      const { name } = request.postDataJSON();
      if (this.nodes.some((n) => n.owner === user && n.name === name))
        return text(409, "that name is taken");
      return route.fulfill({
        status: 201,
        json: { ...view(this.node(user, name, "pending")), ...token() },
      });
    }
    const node = this.nodes.find(
      (node) => node.id === id && (node.owner === user || user.admin),
    );
    if (!node) return text(404, "no such node");
    if (action === "join-token") return route.fulfill({ json: token() });
    if (request.method() === "PATCH") {
      if (node.owner !== user) return text(403, "only a node's owner");
      const { name } = request.postDataJSON();
      if (
        this.nodes.some(
          (n) => n !== node && n.owner === user && n.name === name,
        )
      )
        return text(409, "that name is taken");
      node.name = name;
      return route.fulfill({ json: view(node) });
    }
    this.nodes = this.nodes.filter((other) => other !== node);
    return route.fulfill({ status: 204 });
  }
}

/** An installation with one project named after it. */
function installation(route: Route, path: string, name: string) {
  if (path === "/auth/status") return route.fulfill({ status: 204 });
  if (/\/(Watch|Listen)$/.test(path)) return;
  if (path === "/cxz.InstallationService/Version")
    return route.fulfill({ json: { projectBackend: "docker" } });
  return route.fulfill({
    json:
      path === "/cxz.ProjectService/List"
        ? {
            items: [
              {
                id: Buffer.alloc(16, name).toString("base64"),
                alias: name.toLowerCase(),
                name: `${name} project`,
                workspace: "/workspace",
              },
            ],
          }
        : {},
  });
}

async function open(page: Page, hub: Hub, path: string) {
  await hub.serve(page);
  await page.goto(path);
}
const mine = (page: Page) => page.getByRole("table", { name: "Your nodes" });
const controls = (page: Page, name: string) =>
  mine(page).getByRole("button", { name: `Controls for ${name}` });

test("a hub offers its provider first and keeps the address", async ({
  page,
}) => {
  const hub = new Hub();
  // A bookmark into a node: the list before signing in does not have it, and
  // that is not the same as the node not being there.
  await open(page, hub, "/project?conn=%40box");
  const sso = page.getByRole("link", { name: "Sign in with SSO" });
  await expect(sso).toHaveAttribute(
    "href",
    /\/auth\/oidc\/login\?return=%2Fproject%3Fconn%3D%2540box$/,
  );
  await expect(page.getByLabel("Administrator token")).toHaveCount(0);
  await page
    .getByRole("button", { name: "Use the administrator token" })
    .click();
  await expect(page.getByLabel("Administrator token")).toBeFocused();
  expect(hub.installation).toEqual([]);

  // A refusal is a page of the hub's, and leads back to another try.
  await page.route("**/auth/oidc/login?*", (route) =>
    route.fulfill({
      status: 403,
      contentType: "text/html; charset=utf-8",
      body: '<p>This account may not sign in to this hub.</p><a href="/">Back to sign in</a>',
    }),
  );
  await sso.click();
  await expect(
    page.getByText("This account may not sign in to this hub."),
  ).toBeVisible();
  await page.goBack();
  await expect(sso).toBeVisible();
  await expect(page).toHaveURL(/\/project\?conn=/);
  await sso.click();
  await page.getByRole("link", { name: "Back to sign in" }).click();
  await expect(sso).toBeVisible();

  // Back from the provider, the page loads with a session and without a reload
  // of anything it knew before.
  hub.user = alice;
  hub.node(alice, "box", "attached");
  await page.goto("/project?conn=%40box");
  await expect(page.getByRole("link", { name: /box project/ })).toBeVisible();
  expect(hub.installation).toEqual([]);
});

test("a hub without a provider asks for the token only", async ({ page }) => {
  const hub = new Hub();
  hub.methods = { token: true, oidc: false };
  await open(page, hub, "/session");
  await expect(page.getByLabel("Web access token")).toBeVisible();
  await expect(page.getByRole("link", { name: /SSO/ })).toHaveCount(0);
});

test("the token signs in an administrator, whose list is asked for again", async ({
  page,
}) => {
  const hub = new Hub();
  const box = hub.node(alice, "box", "detached");
  await open(page, hub, "/setting/connection");
  await page
    .getByRole("button", { name: "Use the administrator token" })
    .click();
  const token = page.getByLabel("Administrator token");
  await token.fill("bad");
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  await expect(page.getByRole("alert")).toContainText("invalid token");
  await token.fill("good");
  await page.getByRole("button", { name: "Connect", exact: true }).click();

  // The hub's own installation is a connection now, and Alice's node is not.
  const connections = page.locator(".connection-list tbody tr");
  await expect(connections).toHaveCount(1);
  await expect(connections).toContainText("origin");
  await expect(connections).toContainText("served this page");
  await expect(page.getByText("No nodes yet.")).toBeVisible();
  const everyone = page.getByRole("table", { name: "Everyone's nodes" });
  await expect(everyone.getByRole("row", { name: /box/ })).toContainText(
    "alice@example.com",
  );
  await expect(everyone.getByRole("link")).toHaveCount(0);
  await everyone.getByRole("button", { name: "Controls for box" }).click();
  await expect(page.getByRole("menuitem")).toHaveText(["Remove"]);
  await page.getByRole("menuitem", { name: "Remove" }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Remove", exact: true })
    .click();
  await expect(everyone).toHaveCount(0);
  expect(hub.nodes).not.toContain(box);

  await page.getByRole("button", { name: "Profile", exact: true }).click();
  await expect(page.getByRole("group", { name: "Signed in as" })).toContainText(
    "Administrator",
  );
  await page.getByRole("menuitem", { name: "Sign out", exact: true }).click();
  await expect(
    page.getByRole("link", { name: "Sign in with SSO" }),
  ).toBeVisible();
});

test("an administrator sees whose nodes are suspended", async ({ page }) => {
  const hub = new Hub();
  hub.user = root;
  hub.node(alice, "box", "suspended");
  hub.node(
    { ...alice, id: "00000000-0000-8000-8000-0000000000b0", email: "" },
    "bobs",
    "detached",
  );
  await open(page, hub, "/setting/connection");
  const everyone = page.getByRole("table", { name: "Everyone's nodes" });
  const box = everyone.getByRole("row", { name: /box/ });
  await expect(box).toContainText("alice@example.com");
  await expect(box.getByText("suspended", { exact: true })).toHaveAttribute(
    "title",
    /may no longer sign in/,
  );
  // Without an email somebody is still not taken for the token's user.
  const bobs = everyone.getByRole("row", { name: /bobs/ });
  await expect(bobs).toContainText("Alice");
  await expect(bobs).not.toContainText("suspended");
  await everyone.getByRole("button", { name: "Controls for box" }).click();
  await expect(page.getByRole("menuitem")).toHaveText(["Remove"]);
});

test("somebody without nodes adds one, and it opens once it attaches", async ({
  page,
}) => {
  const hub = new Hub();
  hub.user = alice;
  await open(page, hub, "/session");
  await expect(
    page.getByRole("heading", { name: "Add a node to get started" }),
  ).toBeVisible();
  await expect(page.getByRole("alert")).toHaveCount(0);

  await page.getByRole("button", { name: "Add node" }).click();
  const dialog = page.getByRole("dialog");
  const name = dialog.getByLabel("Name");
  for (const bad of ["", "-box", "My Box"]) {
    await name.fill(bad);
    await dialog.getByRole("button", { name: "Add node" }).click();
    await expect(dialog.getByRole("alert")).toContainText("1–40 lowercase");
  }
  expect(hub.nodes).toHaveLength(0);
  await name.fill("box");
  await dialog.getByRole("button", { name: "Add node" }).click();
  await expect(dialog.locator("li code")).toHaveText([
    `cxz web join --token ${"1".repeat(64)} https://127.0.0.1:18081`,
    "cxz web up",
  ]);
  await expect(dialog).toContainText(
    "comes from a private CA, the machine does not know it. Put this before the hub's address in the first command: --hub-ca-file CA.pem",
  );
  await expect(dialog).toContainText("shown once");
  await expect(dialog.getByRole("button", { name: "Copy" })).toHaveCount(2);
  // The only place the token is told does not go away by accident.
  await page.keyboard.press("Escape");
  await expect(dialog.getByRole("status").last()).toHaveText(
    "Waiting for box to attach…",
  );

  const [node] = hub.nodes;
  node!.state = "detached";
  node!.joined = 5;
  await expect(mine(page)).toContainText("not attached");
  node!.state = "attached";
  await expect(dialog.getByRole("status").last()).toHaveText(
    "box is attached.",
  );
  await dialog.getByRole("button", { name: "Open" }).click();
  await expect(page).toHaveURL(new RegExp(`conn=${node!.id}`));
  await page.getByRole("link", { name: "Projects view", exact: true }).click();
  await expect(page.getByRole("link", { name: /box project/ })).toBeVisible();

  await page.getByRole("button", { name: "Profile", exact: true }).click();
  await expect(page.getByRole("group", { name: "Signed in as" })).toHaveText(
    /Alice.*alice@example\.com/,
  );
  // None of this is any business of the hub's own installation.
  expect(hub.installation).toEqual([]);
});

test("a hub without access tokens does not offer them", async ({ page }) => {
  const hub = new Hub();
  hub.user = alice;
  hub.node(alice, "box", "attached");
  const section = page.getByRole("region", { name: "Access tokens" });
  await open(page, hub, "/setting/connection");
  await expect(section).toContainText("No access tokens yet.");

  hub.accessTokens = false;
  const asked = page.waitForResponse("**/hub/tokens");
  await page.reload();
  expect((await asked).status()).toBe(404);
  await expect(mine(page)).toBeVisible();
  await expect(section).toHaveCount(0);
  await expect(page.getByRole("alert")).toHaveCount(0);
});

test("a hub that updates no nodes does not offer it", async ({ page }) => {
  const hub = new Hub();
  hub.user = alice;
  const box = hub.node(alice, "box", "attached");
  hub.updates = [
    {
      id: box.id,
      name: "box",
      state: "attached",
      status: { running: {}, mode: "", refuses: "too_old" },
    },
  ];
  const section = page.getByRole("region", { name: "Updates of nodes" });
  await open(page, hub, "/setting/connection");
  await expect(section).toContainText(
    "This node is too old to be updated from the hub",
  );
  await expect(section.getByRole("button")).toHaveCount(0);

  hub.updates = undefined;
  const asked = page.waitForResponse("**/hub/updates");
  await page.reload();
  expect((await asked).status()).toBe(404);
  await expect(mine(page)).toBeVisible();
  await expect(section).toHaveCount(0);
  await expect(page.getByRole("alert")).toHaveCount(0);
});

test("a second node joins without disturbing the first, is rotated and removed", async ({
  page,
}) => {
  const hub = new Hub();
  hub.user = alice;
  hub.node(alice, "first", "attached");
  const second = hub.node(alice, "second", "pending");
  let statuses = 0;
  page.on("request", (request) => {
    if (request.url().endsWith(`${hub.nodes[0]!.id}/auth/status`)) statuses++;
  });
  await open(page, hub, "/setting/connection");
  const connections = page.locator(".connection-list tbody tr");
  await expect(connections).toHaveCount(1);
  await expect(mine(page).getByRole("row", { name: /second/ })).toContainText(
    "not joined yet",
  );
  second.state = "attached";
  second.joined = 7;
  await expect(connections).toHaveCount(2);
  await expect(connections.nth(1)).toContainText("through this hub");
  await expect(connections.nth(1)).not.toContainText("served this page");

  await controls(page, "second").click();
  await page.getByRole("menuitem", { name: "New join token" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText(
    "stays connected until the new token is used",
  );
  expect(hub.tokens).toHaveLength(0);
  await dialog.getByRole("button", { name: "Make token" }).click();
  await expect(dialog.locator("code").first()).toContainText("1".repeat(64));
  // Attached still means the old credential until the machine joined again.
  await page.waitForTimeout(2500);
  await expect(dialog.getByRole("status").last()).toContainText(
    "Waiting for second",
  );
  second.joined = 9;
  await expect(dialog.getByRole("status").last()).toHaveText(
    "second is attached.",
  );
  await dialog.getByRole("button", { name: "Close" }).click();

  await controls(page, "second").click();
  await page.getByRole("menuitem", { name: "Remove" }).click();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  expect(hub.nodes).toContain(second);
  await controls(page, "second").click();
  await page.getByRole("menuitem", { name: "Remove" }).click();
  await dialog.getByRole("button", { name: "Remove", exact: true }).click();
  await expect(connections).toHaveCount(1);
  await expect(mine(page)).not.toContainText("second");
  // The first node's client was made once and lived through all of it.
  expect(statuses).toBe(1);
  expect(hub.installation).toEqual([]);
});

test("a node that is not attached is waited for, and can still be managed", async ({
  page,
}) => {
  const hub = new Hub();
  hub.user = alice;
  const node = hub.node(alice, "box", "detached");
  await open(page, hub, `/c/${node.id}/`);
  await expect(
    page.getByRole("heading", { name: "Waiting for this connection" }),
  ).toBeVisible();
  await page.getByRole("link", { name: "Manage nodes" }).click();

  // The token stays on screen when the node it is for comes back.
  await controls(page, "box").click();
  await page.getByRole("menuitem", { name: "New join token" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Make token" }).click();
  node.state = "attached";
  node.joined = 9;
  await expect(dialog.getByRole("status").last()).toHaveText(
    "box is attached.",
  );
  await dialog.getByRole("button", { name: "Close" }).click();
  await expect(
    page.locator(".connection-list tbody tr").filter({ hasText: "box" }),
  ).toBeVisible();
  expect(hub.installation).toEqual([]);
});

test("a node is renamed where it stands, and its address follows", async ({
  page,
}) => {
  const hub = new Hub();
  hub.user = alice;
  const box = hub.node(alice, "box", "attached");
  hub.node(alice, "stays", "attached");
  let statuses = 0;
  page.on("request", (request) => {
    if (request.url().endsWith(`${hub.nodes[1]!.id}/auth/status`)) statuses++;
  });
  await open(page, hub, "/setting/connection?conn=%40box");
  const connections = page.locator(".connection-list tbody tr");
  await expect(connections).toHaveCount(2);
  await controls(page, "box").click();
  await expect(page.getByRole("menuitem")).toHaveText([
    "Rename",
    "New join token",
    "Remove",
  ]);
  await page.getByRole("menuitem", { name: "Rename" }).click();
  const dialog = page.getByRole("dialog");
  const name = dialog.getByRole("textbox", { name: "Name" });
  const rename = dialog.getByRole("button", { name: "Rename" });
  await expect(name).toHaveValue("box");
  await expect(rename).toBeDisabled();
  await name.fill("My Box");
  await rename.click();
  await expect(dialog.getByRole("alert")).toContainText("1–40 lowercase");
  await name.fill("stays");
  await expect(dialog.getByRole("alert")).toHaveCount(0);
  await rename.click();
  await expect(dialog.getByRole("alert")).toContainText("that name is taken");
  await expect(name).toHaveAttribute("aria-invalid", "true");
  expect(box.name).toBe("box");
  await name.fill("laptop");
  await rename.click();

  await expect(dialog).toHaveCount(0);
  await expect(mine(page).getByRole("link", { name: "laptop" })).toBeVisible();
  await expect(connections.filter({ hasText: "laptop" })).toHaveCount(1);
  await expect(connections.filter({ hasText: "box" })).toHaveCount(0);
  await expect(page).toHaveURL(new RegExp(`conn=${box.id}`));
  await expect(page.getByText("Not found")).toHaveCount(0);
  await mine(page).getByRole("link", { name: "laptop" }).click();
  await page.getByRole("link", { name: "Projects view", exact: true }).click();
  await expect(
    page.getByRole("link", { name: /laptop project/ }).first(),
  ).toBeVisible();
  expect(statuses).toBe(1);
});

test("removing the node an address names leaves the address of another", async ({
  page,
}) => {
  const hub = new Hub();
  hub.user = alice;
  const gone = hub.node(alice, "gone", "attached");
  hub.node(alice, "stays", "attached");
  await open(page, hub, `/setting/connection?conn=${gone.id}`);
  const connections = page.locator(".connection-list tbody tr");
  await expect(connections).toHaveCount(2);
  const remove = async (name: string) => {
    await controls(page, name).click();
    await page.getByRole("menuitem", { name: "Remove" }).click();
    await page
      .getByRole("dialog")
      .getByRole("button", { name: "Remove", exact: true })
      .click();
  };
  await remove("gone");
  await expect(connections).toHaveCount(1);
  await expect(connections).toContainText("stays");
  await expect(page).toHaveURL(/\/setting\/connection$/);
  // The last one leaves the page a person without nodes gets.
  await remove("stays");
  await expect(
    page.getByRole("heading", { name: "Add a node to get started" }),
  ).toBeVisible();
});

test("a page that loses its session asks to sign in, without a reload", async ({
  page,
}) => {
  const hub = new Hub();
  hub.user = alice;
  hub.node(alice, "box", "attached");
  await open(page, hub, "/project?conn=%40box");
  await expect(page.getByRole("link", { name: /box project/ })).toBeVisible();
  let asked = 0;
  page.on("request", (request) => {
    if (new URL(request.url()).pathname === "/auth/status") asked++;
  });
  await hub.signOut();
  await expect(
    page.getByRole("link", { name: "Sign in with SSO" }),
  ).toBeVisible();
  await expect(page.getByRole("status")).toContainText(
    "Your session has ended.",
  );
  // Which is all the browser can tell somebody who was suspended: the hub ends
  // their session and says nothing else until they try again.
  await expect(page.getByRole("status")).toContainText(
    "no longer admits this account",
  );
  await expect(page).toHaveURL(/\/project\?conn=/);
  await page.waitForTimeout(3000);
  expect(asked).toBe(1);
});

for (const named of [true, false])
  test(`a node taken away while it is open is said to be gone${named ? "" : ", when no address names it"}`, async ({
    page,
  }) => {
    const hub = new Hub();
    hub.user = alice;
    const box = hub.node(alice, "box", "attached");
    hub.node(alice, "stays", "attached");
    await open(page, hub, named ? `/project?conn=${box.id}` : "/project");
    await expect(
      page.getByRole("link", { name: /box project/ }).first(),
    ).toBeVisible();
    await hub.remove(box);
    await expect(
      page.getByRole("heading", { name: "box is gone" }),
    ).toBeVisible();
    await expect(page.getByRole("alert")).toContainText("It was removed");
    await page.getByRole("button", { name: "Manage nodes" }).click();
    await expect(page).toHaveURL(/\/setting\/connection$/);
    await expect(mine(page)).toContainText("stays");
    await expect(mine(page)).not.toContainText("box");
    await page
      .getByRole("link", { name: "Projects view", exact: true })
      .click();
    await expect(
      page.getByRole("link", { name: /stays project/ }).first(),
    ).toBeVisible();
  });

test("the last node taken away leads to adding one", async ({ page }) => {
  const hub = new Hub();
  hub.user = alice;
  const box = hub.node(alice, "box", "attached");
  await open(page, hub, "/project");
  await expect(page.getByRole("link", { name: /box project/ })).toBeVisible();
  await hub.remove(box);
  await expect(
    page.getByRole("heading", { name: "box is gone" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Back to sessions" }).click();
  await expect(
    page.getByRole("heading", { name: "Add a node to get started" }),
  ).toBeVisible();
});

test("a start that outlasts its call goes on, and its failure is told", async ({
  page,
}) => {
  const hub = new Hub();
  hub.user = alice;
  hub.node(alice, "box", "attached");
  let status: Record<string, unknown> = {
    containerState: "CONTAINER_STATE_ABSENT",
  };
  const project = () => ({
    id: Buffer.alloc(16, "box").toString("base64"),
    alias: "box",
    name: "box project",
    workspace: "/workspace",
    status,
  });
  await hub.serve(page);
  await page.route(/\/cxz\.ProjectService\/(List|Get|Start)$/, (route) => {
    const { pathname } = new URL(route.request().url());
    if (pathname.endsWith("/List"))
      return route.fulfill({ json: { items: [project()] } });
    if (pathname.endsWith("/Get")) return route.fulfill({ json: project() });
    status = {
      ...status,
      provisionState: "running",
      provisionStep: "resources",
    };
    return route.fulfill({
      status: 504,
      json: { code: "deadline_exceeded", message: "the operation timed out" },
    });
  });
  await page.goto("/project/box?conn=%40box");
  await page.getByRole("button", { name: "Start", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Start", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  const information = page.getByRole("region", { name: "Information" });
  const progress = information.getByText("The project is being started");
  await expect(progress).toHaveText(
    "The project is being started, which can take minutes. resources",
  );
  await expect(
    page.getByRole("button", { name: "Start", exact: true }),
  ).toBeDisabled();

  status = {
    containerState: "CONTAINER_STATE_ABSENT",
    provisionState: "failed",
    error: "docker compose: pull access denied",
  };
  // What the Manager sees when it is read reaches the watch, which is not here.
  await page.getByRole("button", { name: "Refresh", exact: true }).click();
  await expect(information.getByRole("alert")).toContainText(
    "docker compose: pull access denied",
  );
  await expect(progress).toHaveCount(0);
});

test("an account says how it stands on each node, and what can be done there", async ({
  page,
}) => {
  const hub = new Hub();
  hub.user = alice;
  const nodes = [
    "in",
    "out",
    "own",
    "off",
    "taken",
    "edited",
    "kind",
    "old",
    "away",
  ].map((name) => ({ ...hub.node(alice, name, "attached"), local: [] }));
  const held = {
    alias: "work",
    name: "Mine",
    description: "",
    agent: "claude",
    auth_backend: "project-local-oauth",
    pinned: true,
  };
  const at = [
    { status: "synced", login: "ready" },
    { status: "synced", login: "login_required" },
    { status: "synced", login: "session_scoped" },
    { status: "excluded", excluded: true },
    { status: "conflict", reason: "alias" },
    { status: "conflict", reason: "changed", held },
    { status: "conflict", reason: "kind", held },
    { status: "needs_update" },
    { status: "detached" },
  ].map((value, i) => ({ node: nodes[i]!.id, ...value }));
  const account = { ...held, key: "hub-1", name: "Work", nodes: at };
  hub.accounts = { accounts: [account], nodes };
  await open(page, hub, "/setting/connection");
  const row = page
    .getByRole("table", { name: "Your accounts" })
    .getByRole("row", { name: /work/ });
  await expect(row.getByRole("listitem")).toHaveText([
    "in: logged in",
    "out: needs a login there",
    "own: each session logs in",
    "off: not used there",
    "taken: its alias is taken there",
    "edited: changed there",
    "kind: another agent's account there",
    "old: needs an update of cxz",
    "away: once it attaches",
  ]);
  const dialog = page.getByRole("dialog");
  const choices = async (node: string, names: string[]) => {
    await row.getByRole("button", { name: new RegExp(`^${node}:`) }).click();
    await expect(dialog.getByRole("button")).toHaveText([...names, "Cancel"]);
  };
  const cancel = async () => {
    await dialog.getByRole("button", { name: "Cancel" }).click();
    await expect(dialog).toHaveCount(0);
  };
  const exclude = "Do not use it on this node";
  await choices("taken", ["Keep the node's", exclude]);
  await expect(dialog).toContainText("the hub does not rename it");
  await cancel();
  await choices("kind", ["Keep the node's"]);
  await cancel();
  await choices("off", ["Use it on this node"]);
  await cancel();
  await choices("edited", ["Keep the node's", "Use the hub's version"]);
  await expect(dialog).toContainText(
    "On the node: work · Mine · bound to a provider account",
  );
  await dialog.getByRole("button", { name: "Use the hub's version" }).click();
  await expect(dialog).toHaveCount(0);
  await choices("in", [exclude]);
  await dialog.getByRole("button", { name: exclude }).click();
  await expect(dialog).toHaveCount(0);
  expect(hub.decided).toEqual([
    `/hub/accounts/hub-1/resolve {"node":"${nodes[5]!.id}","use":"hub"}`,
    `/hub/accounts/hub-1/exclude {"node":"${nodes[0]!.id}","excluded":true}`,
  ]);
  expect(hub.installation).toEqual([]);
});

test("a hub without accounts of its own does not offer them", async ({
  page,
}) => {
  const hub = new Hub();
  hub.user = alice;
  hub.node(alice, "box", "attached");
  const section = page.getByRole("region", { name: "Your accounts" });
  await open(page, hub, "/setting/connection");
  await expect(section).toContainText("No accounts yet.");

  hub.accounts = undefined;
  const asked = page.waitForResponse("**/hub/accounts");
  await page.reload();
  expect((await asked).status()).toBe(404);
  await expect(mine(page)).toBeVisible();
  await expect(section).toHaveCount(0);
  await expect(page.getByRole("alert")).toHaveCount(0);
});
