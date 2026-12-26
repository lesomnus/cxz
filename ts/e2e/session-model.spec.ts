import { expect, test, type Page } from "@playwright/test";

const id = (byte: number) => Buffer.alloc(16, byte).toString("base64");
const accounts = [
  { id: id(21), alias: "work", name: "Work account", agent: "codex" },
  { id: id(22), alias: "home", name: "Home account", agent: "claude" },
];

async function signIn(page: Page) {
  await page.request.post("/auth/login", {
    headers: { Origin: "https://127.0.0.1:18081" },
    data: { token: "a".repeat(32) },
  });
}

// The accounts and the creation are this test's; everything else is the gateway
// fixture's. Creation fails so that the dialog stays open to be read.
async function creation(page: Page) {
  const added: { model?: string; clientId: string }[] = [];
  await page.route("**/cxz.AccountService/List", (route) =>
    route.fulfill({ json: { items: accounts } }),
  );
  await page.route("**/cxz.AccountService/Models", (route) =>
    route.fulfill({
      json:
        route.request().postDataJSON().alias === "work"
          ? {
              models: [
                { id: "gpt-large", name: "GPT Large", default: true },
                { id: "gpt-mini", name: "GPT Mini" },
              ],
            }
          : { needsLogin: true },
    }),
  );
  await page.route("**/cxz.AuthBindingService/Add", (route) =>
    route.fulfill({ json: { bindingId: "binding" } }),
  );
  await page.route("**/cxz.SessionService/Add", (route) => {
    added.push(route.request().postDataJSON());
    return route.fulfill({
      status: 503,
      json: { code: "unavailable", message: "not in this fixture" },
    });
  });
  await signIn(page);
  await page.goto("/session");
  const open = async () => {
    await page
      .getByRole("main", { name: "Sessions", exact: true })
      .getByRole("button", { name: "Add session", exact: true })
      .first()
      .click();
    return page.getByRole("dialog", { name: "Add session", exact: true });
  };
  return { added, open };
}
async function pick(page: Page, menu: string, option: RegExp) {
  await page
    .getByRole("dialog", { name: "Add session", exact: true })
    .getByRole("combobox", { name: menu, exact: true })
    .click();
  await page.getByRole("option", { name: option }).click();
}
const savedSettings = (page: Page) =>
  page.evaluate(() => JSON.parse(localStorage.getItem("settings") ?? "{}"));

test("a new session starts from the chosen model, remembered per agent in this browser", async ({
  page,
}) => {
  const f = await creation(page);
  let dialog = await f.open();
  const model = dialog.getByRole("combobox", { name: "Model", exact: true });
  const remember = dialog.getByRole("checkbox", {
    name: "Default for this agent in this browser",
  });
  const confirm = dialog.getByRole("button", { name: "Confirm", exact: true });
  await expect(model).toBeDisabled();
  await pick(page, "Account", /Work account/);
  await expect(model).toHaveText("Provider default");
  await expect(remember).toBeDisabled();

  await confirm.click();
  await expect.poll(() => f.added.length).toBe(1);
  // Unset on the wire: the provider's default is not a model of its own.
  expect(f.added[0].model ?? "").toBe("");

  await expect(confirm).toBeEnabled();
  await pick(page, "Model", /GPT Mini/);
  await remember.check();
  await confirm.click();
  await expect.poll(() => f.added.length).toBe(2);
  expect(f.added[1].model).toBe("gpt-mini");
  expect(f.added[1].clientId).not.toBe(f.added[0].clientId);
  expect(await savedSettings(page)).toMatchObject({
    "session.defaultModel.codex": "gpt-mini",
  });

  await page.reload();
  dialog = await f.open();
  await pick(page, "Account", /Work account/);
  await expect(model).toHaveText("GPT Mini");
  // Another agent has its own default, and an unread catalog says why.
  await pick(page, "Account", /Home account/);
  await expect(model).toHaveText("Provider default");
  await expect(dialog).toContainText("needs a login under Settings");
  await pick(page, "Account", /Work account/);
  await pick(page, "Model", /Provider default/);
  await remember.check();
  await confirm.click();
  await expect.poll(() => f.added.length).toBe(3);
  expect(f.added[2].model ?? "").toBe("");
  expect(await savedSettings(page)).not.toHaveProperty([
    "session.defaultModel.codex",
  ]);
});

test("a new session starts from the installation's default, set in Settings", async ({
  page,
}) => {
  const f = await creation(page);
  await page.goto("/setting/installation");
  const section = page
    .locator('[data-settings-topic="installation"]')
    .getByRole("region", { name: "New sessions", exact: true });
  const codex = section.locator('[data-model-default="codex"]');
  const saved = codex.getByRole("combobox", {
    name: "Default model for Codex",
    exact: true,
  });
  await expect(codex.getByRole("status")).toHaveText(
    /^Reported for Work account at \d\d:\d\d\.$/,
  );
  await expect(saved).toHaveText("Provider default");
  await expect(
    section.locator('[data-model-default="claude"]').getByRole("status"),
  ).toContainText("needs a login under Settings");

  // The list is the provider's when asked again.
  await page.route("**/cxz.AccountService/Models", (route) =>
    route.fulfill({
      json: {
        models: [{ id: "gpt-mini" }, { id: "gpt-new", name: "GPT New" }],
      },
    }),
  );
  await codex
    .getByRole("button", { name: "Refresh the Codex model list" })
    .click();
  await saved.click();
  await page.getByRole("option", { name: "GPT New" }).click();
  await expect(saved).toHaveText("GPT New");
  expect(await savedSettings(page)).not.toHaveProperty([
    "session.defaultModel.codex",
  ]);

  await page.goto("/session");
  let dialog = await f.open();
  await pick(page, "Account", /Work account/);
  const model = dialog.getByRole("combobox", { name: "Model", exact: true });
  const confirm = dialog.getByRole("button", { name: "Confirm", exact: true });
  await expect(model).toHaveText("GPT New");
  await expect(dialog).toContainText("The default of this installation");
  await confirm.click();
  await expect.poll(() => f.added.length).toBe(1);
  expect(f.added[0].model).toBe("gpt-new");

  // A browser may prefer the provider's own over it.
  await expect(confirm).toBeEnabled();
  await pick(page, "Model", /Provider default/);
  await dialog
    .getByRole("checkbox", { name: "Default for this agent in this browser" })
    .check();
  await confirm.click();
  await expect.poll(() => f.added.length).toBe(2);
  expect(f.added[1].model ?? "").toBe("");
  await page.goto("/setting/installation");
  await expect(codex).toContainText(
    "This browser starts with Provider default instead.",
  );
  await codex.getByRole("button", { name: "Use the installation's" }).click();
  await expect(codex).not.toContainText("This browser starts with");
  await page.goto("/session");
  dialog = await f.open();
  await pick(page, "Account", /Work account/);
  await expect(model).toHaveText("GPT New");

  // The fixture's installation outlives this test.
  await page.goto("/setting/installation");
  await saved.click();
  await page.getByRole("option", { name: "Provider default" }).click();
  await expect(saved).toHaveText("Provider default");
});

test("a default model is chosen before anybody logs in, from the agent's list or typed", async ({
  page,
}) => {
  await creation(page);
  await page.route("**/cxz.AccountService/Models", (route) =>
    route.fulfill({
      json: {
        needsLogin: true,
        models: [
          { id: "default", name: "Default (recommended)", default: true },
          { id: "opus", name: "Opus" },
        ],
      },
    }),
  );
  await page.goto("/setting/installation");
  const claude = page.locator('[data-model-default="claude"]');
  const saved = claude.getByRole("combobox", {
    name: "Default model for Claude",
    exact: true,
  });
  await expect(claude.getByRole("status")).toContainText(
    "What the agent offers.",
  );
  await saved.click();
  await page.getByRole("option", { name: "Opus" }).click();
  await expect(saved).toHaveText("Opus");

  await saved.click();
  await page.getByRole("option", { name: "Another model…" }).click();
  const typed = claude.getByRole("textbox", { name: "Model ID", exact: true });
  const save = claude.getByRole("button", { name: "Save", exact: true });
  await expect(typed).toBeFocused();
  await expect(save).toBeDisabled();
  await typed.fill("-bad");
  await expect(save).toBeDisabled();
  await typed.fill("two words");
  await expect(save).toBeDisabled();
  await typed.press("Escape");
  await expect(typed).toHaveCount(0);
  await expect(saved).toHaveText("Opus");

  await saved.click();
  await page.getByRole("option", { name: "Another model…" }).click();
  await typed.fill(" claude-fixture-9[1m] ");
  await typed.press("Enter");
  await expect(typed).toHaveCount(0);
  await expect(saved).toHaveText("claude-fixture-9[1m]");
  await page.reload();
  await expect(saved).toHaveText("claude-fixture-9[1m]");

  // The fixture's installation outlives this test.
  await saved.click();
  await page.getByRole("option", { name: "Provider default" }).click();
  await expect(saved).toHaveText("Provider default");
});

test("a save that failed shows what the installation has", async ({ page }) => {
  await creation(page);
  let kept: { agent: string; model: string }[] = [];
  await page.route("**/cxz.InstallationService/ModelDefaults", (route) =>
    route.fulfill({ json: { items: kept } }),
  );
  await page.route("**/cxz.InstallationService/SaveModelDefault", (route) => {
    kept = [{ agent: "codex", model: "gpt-mini" }];
    return route.fulfill({
      status: 504,
      json: { code: "deadline_exceeded", message: "no answer in time" },
    });
  });
  await page.goto("/setting/installation");
  const codex = page.locator('[data-model-default="codex"]');
  const saved = codex.getByRole("combobox", {
    name: "Default model for Codex",
    exact: true,
  });
  await expect(saved).toHaveText("Provider default");
  await saved.click();
  await page.getByRole("option", { name: "GPT Mini" }).click();
  await expect(codex.getByRole("alert")).toContainText("no answer in time");
  await expect(saved).toHaveText("GPT Mini");
});

test("a session is not created before the installation's default is known", async ({
  page,
}) => {
  const f = await creation(page);
  let answer!: () => void;
  const asked = new Promise<void>((resolve) => (answer = resolve));
  await page.route(
    "**/cxz.InstallationService/ModelDefaults",
    async (route) => {
      await asked;
      await route.fulfill({
        json: { items: [{ agent: "codex", model: "gpt-mini" }] },
      });
    },
  );
  const dialog = await f.open();
  await pick(page, "Account", /Work account/);
  const confirm = dialog.getByRole("button", { name: "Confirm", exact: true });
  await expect(confirm).toBeDisabled();
  answer();
  await expect(
    dialog.getByRole("combobox", { name: "Model", exact: true }),
  ).toHaveText("GPT Mini");
  await expect(confirm).toBeEnabled();
});

test("an installation without default models still creates sessions", async ({
  page,
}) => {
  const f = await creation(page);
  await page.route("**/cxz.InstallationService/ModelDefaults", (route) =>
    route.fulfill({
      status: 501,
      json: { code: "unimplemented", message: "unknown method" },
    }),
  );
  const dialog = await f.open();
  await pick(page, "Account", /Work account/);
  await dialog.getByRole("button", { name: "Confirm", exact: true }).click();
  await expect.poll(() => f.added.length).toBe(1);
  expect(f.added[0].model ?? "").toBe("");
  await page.goto("/setting/installation");
  await expect(
    page.getByRole("region", { name: "New sessions", exact: true }),
  ).toContainText("does not keep default models");
});

test("the model menu says how old its choices are and asks the agent again", async ({
  page,
}) => {
  await signIn(page);
  await page.goto("/session/demo-chat");
  const model = page.getByRole("combobox", { name: "Model", exact: true });
  await expect(model).toBeEnabled();
  await model.click();
  const refresh = page.getByRole("option", { name: "Refresh choices" });
  await refresh.click();
  await expect(refresh).toHaveCount(0);
  await expect(model).toHaveText("fixture-model");
  await model.click();
  await expect(page.getByText(/^Catalog as of \d\d:\d\d$/)).toBeVisible();
  await expect(page.getByText("Applied value unconfirmed")).toBeVisible();
  await expect(
    page.getByRole("option", { name: "fixture-mini", exact: true }),
  ).toBeVisible();

  // A refusal stays beside the action, and the known choices stay listed.
  await page.route("**/cxz.SessionService/Models", (route) =>
    route.fulfill({
      json: { status: "reading the catalog requires an idle session" },
    }),
  );
  await refresh.click();
  await expect(
    page.getByText("reading the catalog requires an idle session"),
  ).toBeVisible();
  await expect(
    page.getByRole("option", { name: "fixture-mini", exact: true }),
  ).toBeVisible();
});
