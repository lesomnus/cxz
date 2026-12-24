import { devices, expect, test } from "@playwright/test";

test.use({
  ...devices["Desktop Chrome"],
  viewport: { width: 1440, height: 1000 },
});

test("a project shows the configuration in effect and changes it", async ({
  baseURL,
  page,
}) => {
  await page.request.post("/auth/login", {
    headers: { Origin: new URL(baseURL!).origin },
    data: { token: "a".repeat(32) },
  });
  const calls: { method: string; config?: string; trustConfig?: boolean }[] =
    [];
  page.on("request", (request) => {
    const method = /cxz\.ProjectService\/(Start|Stop|Remove)$/.exec(
      new URL(request.url()).pathname,
    )?.[1];
    if (!method) return;
    const { config, trustConfig } = request.postDataJSON();
    calls.push({ method, config, trustConfig });
  });
  await page.goto("/project/demo");
  const information = page.getByRole("region", {
    name: "Information",
    exact: true,
  });
  await expect(information).toContainText("Found automatically");

  await information
    .getByRole("button", { name: "Effective configuration", exact: true })
    .click();
  const view = page.getByRole("dialog", {
    name: "Effective configuration",
    exact: true,
  });
  await expect(view.locator(".view-lines")).toContainText("fixture-merged");
  await expect(view).toContainText(
    "This container was built from the installation's default template.",
  );
  await view.getByRole("button", { name: "Close", exact: true }).click();
  await expect(view).toHaveCount(0);
  expect(calls).toEqual([]);

  await information
    .getByRole("button", { name: "Change configuration", exact: true })
    .click();
  const form = page.getByRole("dialog", {
    name: "Change configuration",
    exact: true,
  });
  await form
    .getByRole("combobox", { name: "Files in the workspace", exact: true })
    .click();
  const config = ".devcontainer/privileged/devcontainer.json";
  await page.getByRole("option", { name: config, exact: true }).click();
  await expect(form).toContainText("all its sessions are stopped");
  await form
    .getByRole("button", { name: "Recreate container", exact: true })
    .click();
  const trust = page.getByRole("dialog", {
    name: "Trust configuration",
    exact: true,
  });
  await expect(trust).toContainText("privileged container requested");
  await trust
    .getByRole("button", { name: "Trust and start", exact: true })
    .click();
  await expect(trust).toHaveCount(0);
  await expect(information).toContainText(config);
  expect(calls).toEqual([
    { method: "Remove", config: undefined, trustConfig: undefined },
    { method: "Start", config, trustConfig: undefined },
    { method: "Start", config, trustConfig: true },
  ]);
});
