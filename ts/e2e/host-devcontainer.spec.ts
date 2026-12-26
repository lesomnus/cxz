import { devices, expect, type Page, test } from "@playwright/test";

test.use({
  ...devices["Desktop Chrome"],
  viewport: { width: 1280, height: 900 },
  permissions: ["clipboard-read", "clipboard-write"],
});

async function signIn(page: Page, baseURL: string) {
  await page.request.post("/auth/login", {
    headers: { Origin: new URL(baseURL).origin },
    data: { token: "a".repeat(32) },
  });
}

const read = async (page: Page, kind: string) => {
  const { files } = await (
    await page.request.get(`/host/devcontainer/${kind}`)
  ).json();
  return (name: string) =>
    Buffer.from(files[name]?.data ?? "", "base64").toString("utf8");
};

test("the Compose override and the template are edited, and access to the host is agreed to", async ({
  baseURL,
  page,
}) => {
  await signIn(page, baseURL!);
  await page.goto("/setting/installation");
  const section = page.getByRole("region", {
    name: "Devcontainer defaults",
    exact: true,
  });
  await expect(section).toContainText("Built-in");
  const dialog = page.getByRole("dialog");
  const write = async (name: string, text: string) => {
    await expect(dialog.locator(".view-lines")).toBeVisible();
    await page.evaluate((text) => navigator.clipboard.writeText(text), text);
    const input = dialog.getByRole("textbox", { name, exact: true });
    await input.press("Control+a");
    await input.press("Control+v");
  };

  const mine =
    "# Mine\nservices:\n  ${DEVCONTAINER_SERVICE}:\n    environment:\n      A: b\n";
  await section.getByRole("button", { name: "Edit Compose override" }).click();
  await write("docker-compose.yaml", mine);
  await dialog.getByRole("button", { name: "Save", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(section.locator("p[role=status]")).toContainText("Saved.");
  expect((await read(page, "compose"))("docker-compose.yaml")).toContain(
    "# Mine",
  );

  // From the connection's menu it is the same editor.
  await page.goto("/setting/connection");
  const more = page
    .getByRole("table", { name: "Connections" })
    .getByRole("row")
    .filter({ has: page.getByRole("cell", { name: baseURL!, exact: true }) })
    .getByRole("cell")
    .last()
    .getByRole("button");
  // The topics above are still being read, and move a menu that is open away.
  await expect(async () => {
    await page.keyboard.press("Escape");
    await more.click({ timeout: 2000 });
    await page
      .getByRole("menuitem", { name: "Compose override", exact: true })
      .click({ timeout: 2000 });
  }).toPass();
  await write(
    "docker-compose.yaml",
    "services: {a: {image: '${CXZ_NOT_YOURS}'}}\n",
  );
  await dialog.getByRole("button", { name: "Save", exact: true }).click();
  await expect(dialog.getByRole("alert")).toContainText("CXZ_NOT_YOURS");
  await write(
    "docker-compose.yaml",
    "services: {a: {image: x, volumes: ['/srv:/srv']}}\n",
  );
  await dialog.getByRole("button", { name: "Save", exact: true }).click();
  await expect(dialog.getByRole("alert")).toContainText('"/srv"');
  expect((await read(page, "compose"))("docker-compose.yaml")).toContain(
    "# Mine",
  );
  await dialog.getByRole("button", { name: "Allow and save" }).click();
  await expect(dialog).toHaveCount(0);
  expect((await read(page, "compose"))("docker-compose.yaml")).toContain(
    "/srv",
  );

  await page.goto("/setting/installation");
  await section.getByRole("button", { name: "Edit template" }).click();
  await expect(dialog).toContainText("copy of the built-in template");
  await dialog
    .getByRole("textbox", { name: "New file path" })
    .fill("scripts/setup.sh");
  await dialog.getByRole("button", { name: "Add file" }).click();
  await write("scripts/setup.sh", "#!/bin/sh\n");
  await dialog.getByRole("button", { name: "Save", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(section).toContainText("This installation's own");
  expect((await read(page, "template"))("scripts/setup.sh")).toBe(
    "#!/bin/sh\n",
  );
  await section
    .getByRole("button", { name: "Use the built-in template" })
    .click();
  await dialog
    .getByRole("button", { name: "Delete and use the built-in" })
    .click();
  await expect(dialog).toHaveCount(0);
  await expect(section).toContainText("Built-in");

  const projects = page.getByRole("region", { name: "Project containers" });
  await projects.getByRole("button", { name: "Check projects" }).click();
  await expect(projects.getByRole("listitem").first()).toContainText(
    "Uses the default template · Needs to be recreated",
  );
});

test("while changes are off, or the files are the host's, there is nothing to press", async ({
  baseURL,
  page,
}) => {
  let changes = false;
  await page.route("**/host/", (route) =>
    route.fulfill({
      json: { changes, host: "ready", topics: ["devcontainer"] },
    }),
  );
  await page.route("**/host/devcontainer", (route) =>
    route.fulfill({
      json: {
        compose: true,
        compose_locked: "move the legacy override",
        template: true,
        template_locked: "the template runs a command on the host",
      },
    }),
  );
  await signIn(page, baseURL!);
  await page.goto("/setting/installation");
  const section = page.getByRole("region", {
    name: "Devcontainer defaults",
    exact: true,
  });
  await expect(section).toContainText("move the legacy override");
  await expect(section.locator("code")).toHaveText(["cxz edit docker-compose"]);
  await expect(section.getByRole("button", { name: /Edit|Use/ })).toHaveCount(
    0,
  );
  changes = true;
  await page.reload();
  await expect(section).toContainText("runs a command on the host");
  await expect(section.getByRole("button", { name: "Edit" })).toHaveCount(2);
  for (const button of await section
    .getByRole("button", { name: "Edit" })
    .all())
    await expect(button).toBeDisabled();
  await expect(
    section.getByRole("button", { name: "Use the built-in template" }),
  ).toHaveCount(0);
});

test("a project of an older Manager is said to be unknown", async ({
  baseURL,
  page,
}) => {
  await page.route("**/cxz.InstallationService/RenderDevcontainer", (route) =>
    route.fulfill({ json: { name: "Demo project" } }),
  );
  await signIn(page, baseURL!);
  await page.goto("/setting/installation");
  const projects = page.getByRole("region", { name: "Project containers" });
  await projects.getByRole("button", { name: "Check projects" }).click();
  await expect(projects.getByRole("listitem").first()).toContainText(
    "Not known",
  );
});
