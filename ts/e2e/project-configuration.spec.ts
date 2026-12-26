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
    const method = /cxz\.ProjectService\/(Check|Start|Stop|Remove)$/.exec(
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
  const alerts = page.getByRole("status").filter({ hasText: "error alerts" });
  const before = await alerts.innerText();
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
  await expect(trust.getByRole("listitem")).toHaveText([
    `Privilegesconfiguration "/host/workspace/${config}":  - "/privileged": privileged container requested`,
    `Host pathconfiguration "/host/workspace/${config}":  - "/mounts/0": bind mount of "/etc", outside the workspace`,
  ]);
  // Nothing is lost by being asked, or by saying no.
  await expect(trust).toContainText("Lost: running work");
  await trust.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(trust).toHaveCount(0);
  await expect(information).not.toContainText(config);
  expect(calls).toEqual([{ method: "Check", config, trustConfig: false }]);
  // Being asked was no failure, so declining leaves no alert behind. The ones
  // there are of what the fixture does not have.
  await expect(alerts).toHaveText(before);

  await information
    .getByRole("button", { name: "Change configuration", exact: true })
    .click();
  await form
    .getByRole("textbox", { name: "Devcontainer configuration", exact: true })
    .fill(config);
  await form
    .getByRole("button", { name: "Recreate container", exact: true })
    .click();
  await trust
    .getByRole("button", { name: "Trust and start", exact: true })
    .click();
  await expect(trust).toHaveCount(0);
  await expect(information).toContainText(config);
  expect(calls.slice(1)).toEqual([
    { method: "Check", config, trustConfig: false },
    { method: "Check", config, trustConfig: false },
    { method: "Check", config, trustConfig: true },
    { method: "Remove", config: undefined, trustConfig: undefined },
    { method: "Start", config, trustConfig: true },
  ]);
});

test("a configuration that leads out of the workspace is not shown and is refused in words", async ({
  baseURL,
  page,
}) => {
  await page.request.post("/auth/login", {
    headers: { Origin: new URL(baseURL!).origin },
    data: { token: "a".repeat(32) },
  });
  let removals = 0;
  page.on("request", (request) => {
    if (request.url().endsWith("/cxz.ProjectService/Remove")) removals++;
  });
  const note =
    'Not shown: "/host/workspace/.devcontainer/devcontainer.json" is outside the project\'s workspace /host/workspace. This devcontainer is image or Dockerfile based, so there are no Compose files to merge.';
  await page.route("**/cxz.InstallationService/RenderDevcontainer", (route) =>
    route.fulfill({
      json: {
        files: [
          {
            name: "devcontainer.json",
            source: "/state/projects/project/devcontainer.json",
            role: "what cxz passed to the devcontainer CLI",
            data: Buffer.from('{"image": "fixture"}\n').toString("base64"),
          },
        ],
        note,
      },
    }),
  );
  await page.goto("/project/demo");
  const information = page.getByRole("region", {
    name: "Information",
    exact: true,
  });
  await information
    .getByRole("button", { name: "Effective configuration", exact: true })
    .click();
  const view = page.getByRole("dialog", {
    name: "Effective configuration",
    exact: true,
  });
  await expect(view).toContainText(note);
  // It has a file of its own; it is only not shown.
  await expect(view).not.toContainText("default template is used");
  await expect(view.getByRole("alert")).toHaveCount(0);
  await view.getByRole("button", { name: "Close", exact: true }).click();
  await expect(view).toHaveCount(0);

  await information
    .getByRole("button", { name: "Change configuration", exact: true })
    .click();
  const form = page.getByRole("dialog", {
    name: "Change configuration",
    exact: true,
  });
  const path = form.getByRole("textbox", {
    name: "Devcontainer configuration",
    exact: true,
  });
  await path.fill("../other/devcontainer.json");
  await form
    .getByRole("button", { name: "Recreate container", exact: true })
    .click();
  await expect(form.getByRole("alert")).toHaveText(
    '"/host/other/devcontainer.json" is outside the project\'s workspace /host/workspace',
  );
  await expect(form).toContainText("Lost: running work");
  expect(removals).toBe(0);
  // Another file can be chosen where this one was refused.
  await path.fill(".devcontainer/devcontainer.json");
  await form
    .getByRole("button", { name: "Recreate container", exact: true })
    .click();
  await expect(form).toHaveCount(0);
  await expect(information).toContainText(".devcontainer/devcontainer.json");
  expect(removals).toBe(1);
});
