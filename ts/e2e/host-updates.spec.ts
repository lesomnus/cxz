import { expect, test, type Page } from "@playwright/test";

async function open(
  page: Page,
  baseURL: string,
  changes: boolean,
  policy: () => object,
) {
  await page.route("**/host/", (route) =>
    route.fulfill({ json: { changes, host: "ready", topics: ["updates"] } }),
  );
  await page.route("**/host/updates", (route) =>
    route.request().method() === "GET"
      ? route.fulfill({ json: policy() })
      : route.fallback(),
  );
  await page.request.post("/auth/login", {
    headers: { Origin: new URL(baseURL).origin },
    data: { token: "a".repeat(32) },
  });
  await page.goto("/setting/installation");
  return page.getByRole("region", { name: "Automatic updates", exact: true });
}

test("automatic updates are paused, and resumed after saying what they do", async ({
  baseURL,
  page,
}) => {
  let enabled = true;
  const policy = () => ({
    enabled,
    channel: "stable",
    update: { reason: "busy this pass", checked_at: "2020-01-01T00:00:00Z" },
  });
  await page.route("**/host/updates", (route) => {
    expect(route.request().method()).toBe("PUT");
    enabled = route.request().postDataJSON().enabled;
    return route.fulfill({ json: policy() });
  });
  const section = await open(page, baseURL!, true, policy);
  await expect(section).toContainText("stable");
  await expect(section).toContainText("busy this pass");
  await section
    .getByRole("button", { name: "Pause automatic updates" })
    .click();
  await expect(section.locator("p[role=status]")).toHaveText(
    "Automatic updates are paused.",
  );
  await section
    .getByRole("button", { name: "Resume automatic updates" })
    .click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("restarts the Manager and agents");
  expect(enabled).toBe(false);
  await dialog.getByRole("button", { name: "Resume", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(section.locator("p[role=status]")).toHaveText(
    "Automatic updates are on.",
  );
  expect(enabled).toBe(true);
});

test("a pin, or changes that are off, leave nothing to press", async ({
  baseURL,
  page,
}) => {
  let changes = true;
  let policy: object = {
    enabled: false,
    channel: "stable",
    pinned: "v1.2.3",
    update: {},
  };
  const section = await open(page, baseURL!, changes, () => policy);
  await expect(section).toContainText("Pinned to v1.2.3");
  await expect(section.getByRole("button", { name: /updates/ })).toHaveCount(0);

  changes = false;
  policy = { enabled: true, channel: "edge", update: {} };
  await page.unroute("**/host/");
  await page.route("**/host/", (route) =>
    route.fulfill({ json: { changes, host: "ready", topics: ["updates"] } }),
  );
  await page.reload();
  await expect(section).toContainText("edge");
  await expect(section.locator("code")).toHaveText([
    "cxz self-update disable --server",
    "cxz self-update mode --server",
  ]);
  await expect(section.getByRole("button", { name: /updates/ })).toHaveCount(0);
});

test("the host agrees to updates from its hub, and takes that back", async ({
  baseURL,
  page,
}) => {
  let mode = "self";
  const policy = () => ({
    enabled: mode === "self",
    mode,
    hub: mode === "hub" ? "https://hub.example" : undefined,
    attached_hub: "https://hub.example",
    channel: "stable",
    update: {},
  });
  await page.route("**/host/updates", (route) => {
    expect(Object.keys(route.request().postDataJSON())).toEqual(["mode"]);
    mode = route.request().postDataJSON().mode;
    return route.fulfill({ json: policy() });
  });
  const section = await open(page, baseURL!, true, policy);
  await expect(section).toContainText("by itself");
  await section
    .getByRole("button", { name: "Let the hub start updates" })
    .click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("https://hub.example");
  expect(mode).toBe("self");
  await dialog.getByRole("button", { name: "Allow", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(section).toContainText("from the hub https://hub.example");
  await expect(
    section.getByRole("button", { name: "Let the hub start updates" }),
  ).toHaveCount(0);
  await section
    .getByRole("button", { name: "Take no updates from the hub" })
    .click();
  await expect(section).toContainText("by hand on the host");
  expect(mode).toBe("manual");
});

test("through a hub there is nothing to set", async ({ baseURL, page }) => {
  const section = await open(page, baseURL!, true, () => ({
    enabled: true,
    mode: "self",
    attached_hub: "https://hub.example",
    channel: "stable",
    update: {},
  }));
  await expect(section.getByRole("button", { name: /updates/ })).toHaveCount(2);
  await page.unroute("**/host/");
  await page.route("**/host/", (route) =>
    route.fulfill({
      json: {
        changes: true,
        host: "ready",
        topics: ["updates"],
        fixed: ["updates"],
      },
    }),
  );
  await page.reload();
  await expect(section).toContainText("This is not changed through a hub");
  await expect(section.getByRole("button", { name: /updates/ })).toHaveCount(0);
});
