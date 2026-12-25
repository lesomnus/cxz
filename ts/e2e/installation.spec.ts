import { expect, test, type Page } from "@playwright/test";

async function open(page: Page, baseURL: string) {
  await page.request.post("/auth/login", {
    headers: { Origin: new URL(baseURL).origin },
    data: { token: "a".repeat(32) },
  });
  await page.goto("/setting/installation");
  return page.locator('[data-settings-topic="installation"]');
}

test("the installation shows its version and controls its Docker engine", async ({
  baseURL,
  page,
}) => {
  // Without the host's own settings on the page, it says where they are.
  await page.route("**/host/", (route) => route.fulfill({ status: 404 }));
  const calls: { method: string; body: unknown }[] = [];
  page.on("request", (request) => {
    const method =
      /cxz\.InstallationService\/((?:Start|Stop|Prune|Save)\w*)$/.exec(
        new URL(request.url()).pathname,
      )?.[1];
    if (method) calls.push({ method, body: request.postDataJSON() });
  });
  const topic = await open(page, baseURL!);
  const version = topic.getByRole("region", { name: "Version", exact: true });
  await expect(version).toContainText("Pinned version");
  await expect(version).toContainText("v9.8.7");
  await expect(version).toContainText("abcdabcdabcd");
  await expect(
    version.getByRole("list", { name: "Host commands" }).locator("code"),
  ).toHaveText([
    "cxz use",
    "cxz use @edge",
    "cxz self-update check --server",
    "cxz self-update apply --server",
  ]);

  const engine = topic.getByRole("region", {
    name: "Docker engine",
    exact: true,
  });
  await expect(engine).toContainText("Running · healthy");
  await expect(engine).toContainText("settings.jsonc");
  const button = (name: string) =>
    engine.getByRole("button", { name, exact: true });

  await button("Clean build cache").click();
  const clean = page.getByRole("dialog", { name: "Clean build cache" });
  await expect(clean).toContainText("Images, containers and volumes are kept");
  await clean.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(clean).toHaveCount(0);
  expect(calls).toEqual([]);
  await button("Clean build cache").click();
  await clean.getByRole("button", { name: "Clean", exact: true }).click();
  await expect(engine.getByRole("status")).toContainText("2GB");
  await expect(engine).toContainText("0B");

  await button("Stop").click();
  const stop = page.getByRole("dialog", { name: "Stop Docker engine" });
  await expect(stop).toContainText("are interrupted");
  await stop.getByRole("button", { name: "Stop", exact: true }).click();
  await expect(engine).toContainText("Not running");
  await expect(button("Stop")).toHaveCount(0);

  await button("Start").click();
  await expect(engine).toContainText("Running · healthy");
  expect(calls).toEqual([
    { method: "PruneEngine", body: {} },
    { method: "StopEngine", body: {} },
    { method: "StartEngine", body: {} },
  ]);
});

test("a failed engine action is reported in place and its state is read again", async ({
  baseURL,
  page,
}) => {
  await page.route("**/cxz.InstallationService/StopEngine", (route) =>
    route.fulfill({
      status: 500,
      json: { code: "internal", message: "engine is busy" },
    }),
  );
  const topic = await open(page, baseURL!);
  const engine = topic.getByRole("region", {
    name: "Docker engine",
    exact: true,
  });
  await engine.getByRole("button", { name: "Stop", exact: true }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Stop", exact: true })
    .click();
  await expect(engine.getByRole("alert")).toContainText("engine is busy");
  await expect(engine).toContainText("Running · healthy");
});

test("a member of a hub is told that its installation is for administrators", async ({
  baseURL,
  page,
}) => {
  let engine = 0;
  // As the gateway answers: a bare 403, not a Connect error.
  await page.route("**/cxz.InstallationService/*", (route) => {
    if (route.request().url().endsWith("/Engine")) engine++;
    return route.fulfill({
      status: 403,
      contentType: "text/plain",
      body: "only an administrator of this hub may use its installation",
    });
  });
  const topic = await open(page, baseURL!);
  await expect(topic).toContainText("Only an administrator of this hub");
  await expect(topic.getByRole("alert")).toHaveCount(0);
  await expect(topic.getByRole("button")).toHaveCount(0);
  expect(engine).toBe(0);
});

test("a Kubernetes installation has no Docker engine to control", async ({
  baseURL,
  page,
}) => {
  await page.route("**/cxz.InstallationService/Version", (route) =>
    route.fulfill({
      json: { version: "sha-1a2b3c4", projectBackend: "kubernetes" },
    }),
  );
  const topic = await open(page, baseURL!);
  await expect(topic).toContainText("image tag of the manager's Deployment");
  await expect(topic).toContainText("Not available here");
  await expect(topic.getByRole("list", { name: "Host commands" })).toHaveCount(
    0,
  );
  await expect(topic.getByRole("alert")).toHaveCount(0);
});
