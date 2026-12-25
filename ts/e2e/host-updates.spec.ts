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
  ]);
  await expect(section.getByRole("button", { name: /updates/ })).toHaveCount(0);
});
