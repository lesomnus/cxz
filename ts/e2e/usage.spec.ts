import { Buffer } from "node:buffer";
import {
  devices,
  expect,
  type Locator,
  type Page,
  type Route,
  test,
} from "@playwright/test";

test.use({
  ...devices["Desktop Chrome"],
  viewport: { width: 1440, height: 1000 },
});

const id = (n: number) => Buffer.alloc(16, n).toString("base64");
const today = () => new Date().toISOString().slice(0, 10);
const values = (tokens: number, cost?: number) => ({
  inputTokens: String(tokens),
  outputTokens: "10",
  finishedTurns: "2",
  tokenReportedTurns: "2",
  ...(cost && { reportedCostUsd: cost, costReportedTurns: "1" }),
});
const usage = (tokens: number, cost?: number) => ({
  json: {
    fromMs: "1",
    toMs: String(Date.now()),
    total: values(tokens, cost),
    days: [{ date: today(), values: values(tokens, cost) }],
  },
});
type Remote = {
  /** The row's id in the list; two rows may share one. */
  id: number;
  /** The hub's own word that it did not reach the gateway. */
  state?: "detached" | "unreachable";
  stats?: (route: Route, account?: string) => Promise<void> | void;
  /** What Version says, or nothing from a manager without one. */
  installation?: string;
  accounts?: { alias: string; name: string; profileKey?: string }[];
};

/** The fixture's own installation as `local`, and others from here. */
async function serve(page: Page, remotes: Record<string, Remote>) {
  await page.request.post("/auth/login", {
    headers: { Origin: "https://127.0.0.1:18081" },
    data: { token: "a".repeat(32) },
  });
  await page.route("**/cxz.ConnectionService/List", (route) =>
    route.fulfill({
      json: {
        items: [
          {
            id: id(1),
            name: "local",
            target: new URL(route.request().url()).origin,
            transport: "origin",
            isDefault: true,
          },
          ...Object.entries(remotes)
            .filter(([name]) => name !== "local")
            .map(([name, { id: n }]) => ({
              id: id(n),
              name,
              target: `https://${name}.example`,
              transport: "gateway",
            })),
        ],
      },
    }),
  );
  await page.route(
    (url) =>
      url.pathname.startsWith("/c/") ||
      /^\/cxz\.(AccountService\/List|SessionService\/ConversationStats|InstallationService\/Version)$/.test(
        url.pathname,
      ),
    (route) => {
      if (route.request().isNavigationRequest()) return route.fallback();
      const { pathname } = new URL(route.request().url());
      const scoped = /^\/c\/([^/]+)(\/.*)$/.exec(pathname);
      const path = scoped?.[2] ?? pathname;
      const remote = scoped
        ? Object.values(remotes).find(
            ({ id: n }) =>
              Buffer.alloc(16, n).toString("hex") ===
              scoped[1]!.replaceAll("-", ""),
          )
        : remotes.local;
      if (!remote) return route.fulfill({ status: 403 });
      if (remote.state)
        return route.fulfill({
          status: remote.state === "detached" ? 503 : 502,
          headers: {
            "Cxz-Connection-State": remote.state,
            "Retry-After": "15",
          },
        });
      if (path === "/auth/status") return route.fulfill({ status: 204 });
      if (path === "/cxz.AccountService/List")
        return route.fulfill({
          json: {
            items: (remote.accounts ?? []).map((account, index) => ({
              id: Buffer.from(account.alias.padEnd(16, String(index))).toString(
                "base64",
              ),
              agent: "claude",
              ...account,
            })),
          },
        });
      if (path === "/cxz.InstallationService/Version")
        return route.fulfill({
          json: { installationId: remote.installation ?? "" },
        });
      if (path === "/cxz.SessionService/ConversationStats") {
        const account = route.request().postDataJSON().account?.id;
        return remote.stats!(
          route,
          account &&
            Buffer.from(account, "base64").toString().replace(/\d+$/, ""),
        );
      }
      if (/\/(Watch|Listen)$/.test(path)) return;
      return route.fulfill({ json: {} });
    },
  );
}

const report = (page: Page) =>
  page.getByRole("region", { name: "Usage of all connections" });
const recent = (page: Page) =>
  report(page).getByRole("region", { name: "Recent 30 days" });
const metric = (scope: Locator, name: string, value: string) =>
  scope
    .locator("dl > div")
    .filter({ hasText: name })
    .getByLabel(value, { exact: true });
const row = (page: Page, table: string, name: string | RegExp) =>
  page.getByRole("table", { name: table }).getByRole("row", { name });

test("usage is totalled over the connections, and accounts by profile key", async ({
  page,
}) => {
  await serve(page, {
    local: {
      id: 1,
      accounts: [
        { alias: "work", name: "Work", profileKey: "work" },
        { alias: "mine", name: "Mine" },
      ],
      stats: (route, account) =>
        route.fulfill(
          account ? usage(account === "work" ? 60 : 40) : usage(100, 0.1),
        ),
    },
    west: {
      id: 2,
      accounts: [
        { alias: "office", name: "Office", profileKey: "work" },
        { alias: "mine", name: "Mine" },
      ],
      stats: (route, account) =>
        route.fulfill(
          account ? usage(account === "office" ? 150 : 50) : usage(200, 0.2),
        ),
    },
  });
  await page.goto("/account");
  const scope = page.getByRole("radiogroup", { name: "Scope" });
  await expect(scope.getByRole("radio", { name: "local" })).toBeChecked();
  await scope.getByRole("radio", { name: "All connections" }).click();
  await expect(page).toHaveURL(/\/account\?scope=all$/);

  await expect(metric(recent(page), "Input tokens", "300")).toBeVisible();
  await expect(metric(recent(page), "Finished turns", "4")).toBeVisible();
  await expect(metric(recent(page), "Reported cost", "$0.3")).toBeVisible();
  await expect(
    metric(
      report(page).getByRole("region", { name: "Daily statistics" }),
      "Input tokens",
      "300",
    ),
  ).toBeVisible();
  await expect(
    report(page).getByRole("button", {
      name: `${today()} (UTC): 4 finished turns`,
    }),
  ).toBeVisible();
  await expect(report(page).getByText(/Partial total/)).toHaveCount(0);
  await expect(
    row(page, "Usage by connection", /^local/).getByLabel("100", {
      exact: true,
    }),
  ).toBeVisible();
  await expect(
    row(page, "Usage by connection", /^west/).getByLabel("200", {
      exact: true,
    }),
  ).toBeVisible();

  // One key is one account; the two without a key only share a name.
  const work = row(page, "Usage by account", /^Work/);
  await expect(work).toContainText("local + west");
  await expect(work.getByLabel("210", { exact: true })).toBeVisible();
  await expect(row(page, "Usage by account", /^Office/)).toHaveCount(0);
  const mine = row(page, "Usage by account", /^Mine/);
  await expect(mine).toHaveCount(2);
  await expect(mine.nth(0).getByLabel("40", { exact: true })).toBeVisible();
  await expect(mine.nth(1).getByLabel("50", { exact: true })).toBeVisible();

  await scope.getByRole("radio", { name: "local" }).click();
  await expect(page).toHaveURL(/\/account$/);
  await expect(page.getByRole("article", { name: "Work" })).toBeVisible();
});

test("a connection that does not answer makes the total partial, not smaller", async ({
  page,
}) => {
  let telemetry = false;
  let release!: () => void;
  const slow = new Promise<void>((resolve) => (release = resolve));
  let localReads = 0;
  await serve(page, {
    local: {
      id: 1,
      stats: (route) => {
        localReads++;
        return route.fulfill(usage(100));
      },
    },
    gone: { id: 2, state: "detached" },
    old: {
      id: 3,
      stats: (route) =>
        telemetry
          ? route.fulfill(usage(200))
          : route.fulfill({
              status: 503,
              json: { code: "unavailable", message: "no telemetry store" },
            }),
    },
    // One installation behind two rows.
    slow: {
      id: 4,
      stats: async (route) => {
        await slow;
        await route.fulfill(usage(1000));
      },
    },
    again: { id: 4 },
  });
  await page.goto("/account?scope=all");
  // What answered is shown while another is still being waited for.
  await expect(metric(recent(page), "Input tokens", "100")).toBeVisible();
  await expect(
    report(page).getByText("Still waiting for: slow, again."),
  ).toBeVisible();
  release();
  await expect(metric(recent(page), "Input tokens", "1100")).toBeVisible();
  await expect(
    report(page).getByText(
      "Partial total: 2 of 4 connections. Not counted: gone, old.",
    ),
  ).toBeVisible();
  const connections = page.getByRole("table", { name: "Usage by connection" });
  await expect(connections.locator("tbody tr")).toHaveCount(4);
  await expect(row(page, "Usage by connection", /^gone/)).toContainText(
    "Unavailable: This connection's gateway is not attached to the hub right now.",
  );
  await expect(row(page, "Usage by connection", /^old/)).toContainText(
    "Unavailable: no telemetry store",
  );
  await expect(row(page, "Usage by connection", /^slow, again/)).toContainText(
    "The same installation, counted once",
  );

  telemetry = true;
  const before = localReads;
  await report(page).getByRole("button", { name: "Refresh" }).click();
  await expect(metric(recent(page), "Input tokens", "1300")).toBeVisible();
  await expect(
    report(page).getByText(
      "Partial total: 3 of 4 connections. Not counted: gone.",
    ),
  ).toBeVisible();
  expect(localReads).toBeGreaterThan(before);
});

test("one installation in two connections is counted once by its own ID", async ({
  page,
}) => {
  const work = [{ alias: "work", name: "Work", profileKey: "work" }];
  await serve(page, {
    local: {
      id: 1,
      installation: "hub",
      accounts: work,
      stats: (route) => route.fulfill(usage(100)),
    },
    // The hub's own machine, joined as a node as well.
    node: {
      id: 2,
      installation: "hub",
      accounts: work,
      stats: (route) => route.fulfill(usage(100)),
    },
    // One machine with its telemetry down on one way to it.
    direct: {
      id: 3,
      installation: "box",
      stats: (route) =>
        route.fulfill({
          status: 503,
          json: { code: "unavailable", message: "no telemetry store" },
        }),
    },
    attached: {
      id: 4,
      installation: "box",
      stats: (route) => route.fulfill(usage(1000)),
    },
    old: { id: 5, stats: (route) => route.fulfill(usage(7)) },
    older: { id: 6, stats: (route) => route.fulfill(usage(7)) },
  });
  await page.goto("/account?scope=all");
  await expect(metric(recent(page), "Input tokens", "1114")).toBeVisible();
  await expect(report(page).getByText(/Partial total/)).toHaveCount(0);
  await expect(
    report(page).getByText("Without an installation ID: old, older."),
  ).toBeVisible();
  await expect(
    page
      .getByRole("table", { name: "Usage by connection" })
      .locator("tbody tr"),
  ).toHaveCount(4);
  await expect(row(page, "Usage by connection", /^local, node/)).toContainText(
    "The same installation, counted once",
  );
  await expect(
    row(page, "Usage by connection", /^direct, attached/).getByLabel("1000", {
      exact: true,
    }),
  ).toBeVisible();
  const account = row(page, "Usage by account", /^Work/);
  await expect(account).toHaveCount(1);
  await expect(account.getByLabel("100", { exact: true })).toBeVisible();
});
