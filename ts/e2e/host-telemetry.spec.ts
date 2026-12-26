import { expect, test, type Page } from "@playwright/test";

const usage = {
  retention_days: 90,
  queue_mib: 64,
  revision: "0/0",
  manager: { retention_days: 90, queue_mib: 64 },
  pending: false,
  database: { state: "running", retention_days: 90 },
  collector: { state: "running", queue_mib: 64 },
  workspace_root: "/work",
  image: "cxz:1",
};

async function open(
  page: Page,
  baseURL: string,
  changes: boolean,
  now: () => object,
) {
  await page.route("**/host/", (route) =>
    route.fulfill({ json: { changes, host: "ready", topics: ["telemetry"] } }),
  );
  await page.route("**/host/telemetry", (route) =>
    route.request().method() === "GET"
      ? route.fulfill({ json: now() })
      : route.fallback(),
  );
  await page.request.post("/auth/login", {
    headers: { Origin: new URL(baseURL).origin },
    data: { token: "a".repeat(32) },
  });
  await page.goto("/setting/installation");
  return page.getByRole("region", { name: "Usage collection", exact: true });
}

test("retention and queue are saved, and shown as not applied", async ({
  baseURL,
  page,
}) => {
  let now: object = usage;
  await page.route("**/host/telemetry", (route) => {
    const { revision, ...limits } = route.request().postDataJSON();
    expect(revision).toBe("0/0");
    if (limits.queue_mib === 13)
      return route.fulfill({ status: 409, json: { message: "changed since" } });
    now = { ...usage, ...limits, pending: true };
    return route.fulfill({ json: now });
  });
  const section = await open(page, baseURL!, true, () => now);
  await expect(section).toContainText("running · 90 days");
  await expect(section).not.toContainText("Not applied yet");
  await section.getByRole("button", { name: "Edit usage collection" }).click();
  const dialog = page.getByRole("dialog");
  const save = dialog.getByRole("button", { name: "Save" });
  await dialog.getByLabel("Days to keep").fill("0");
  await expect(save).toBeDisabled();
  await dialog.getByLabel("Days to keep").fill("30");
  await expect(dialog).toContainText("permanently removed");
  await dialog.getByLabel("Queue on disk (MiB)").fill("13");
  await save.click();
  await expect(dialog.getByRole("alert")).toContainText("changed since");
  await dialog.getByLabel("Queue on disk (MiB)").fill("32");
  await save.click();
  await expect(dialog).toHaveCount(0);
  await expect(section.locator("p[role=status]")).toHaveText(
    "Saved on the host, and not applied yet.",
  );
  await expect(section.locator("code")).toHaveText([
    "cxz install --recreate --workspace-root /work --image cxz:1",
  ]);
});

test("what runs is told from what is set", async ({ baseURL, page }) => {
  const section = await open(page, baseURL!, false, () => ({
    ...usage,
    enabled_ignored: true,
    collector: { state: "exited" },
    database: { state: "running", retention_days: 30 },
  }));
  await expect(section).toContainText("does not follow them yet");
  await expect(section).toContainText("no longer has an effect");
  await expect(section).toContainText("running · 30 days");
  await expect(section.locator("code")).toHaveText(["cxz edit"]);
  await expect(section.getByRole("button", { name: /Edit/ })).toHaveCount(0);
});
