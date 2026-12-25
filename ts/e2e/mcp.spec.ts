import { devices, expect, test } from "@playwright/test";

// Real registrations behind the fixture's Manager, with one session that
// started before anything here; see internal/webui/browser_mcp_test.go.
test.use({
  ...devices["Desktop Chrome"],
  viewport: { width: 1280, height: 1000 },
});

test("an MCP server is registered, edited without its secrets, decided for and removed", async ({
  page,
  baseURL,
}) => {
  const replies: string[] = [];
  page.on("response", async (response) => {
    if (/McpServerService|McpConnectionService/.test(response.url()))
      replies.push(await response.text().catch(() => ""));
  });
  const auth = await page.request.post("/auth/login", {
    headers: { Origin: baseURL! },
    data: { token: "a".repeat(32) },
  });
  expect(auth.ok()).toBe(true);
  await page.goto("/setting/mcp");
  const topic = page.getByRole("region", { name: "MCP servers", exact: true });
  const table = topic.getByRole("table", { name: "MCP servers", exact: true });
  const files = table.getByRole("row", { name: /Files/ });
  await expect(files).toContainText("files · stdio · serve-files --root /work");
  const menu = async (name: string, item: string) => {
    await table.getByRole("button", { name: `Controls for ${name}` }).click();
    await page.getByRole("menuitem", { name: item }).click();
  };

  // One that cxz provides can only be switched.
  await expect(
    table.getByRole("switch", { name: "cxz tasks on by default" }),
  ).toBeChecked();
  await expect(
    table.getByRole("button", { name: "Controls for cxz tasks" }),
  ).toHaveCount(0);

  // The session runs what was saved when it started.
  const session = topic.getByRole("region", { name: "Demo conversation" });
  await expect(session.getByRole("row", { name: /Files/ })).toContainText(
    "Failed",
  );
  const remote = session.getByRole("row", { name: /Remote/ });
  await expect(remote).toContainText("Held by the agent");
  await expect(remote.getByRole("button")).toHaveCount(0);
  await expect(session).not.toContainText("next agent start");

  // Stored values are named, never shown, and stay when they are left alone.
  await menu("Files", "Edit");
  let dialog = page.getByRole("dialog", { name: "Edit MCP server" });
  await expect(dialog.getByLabel("ID")).not.toBeEditable();
  await expect(dialog.getByLabel("Arguments, one in each line")).toHaveValue(
    "--root\n/work dir",
  );
  await expect(dialog.getByLabel("Value of FILES_TOKEN")).toHaveValue("");
  await expect(dialog.getByLabel("Value of FILES_TOKEN")).toHaveAttribute(
    "type",
    "password",
  );
  await dialog.getByLabel("Command").last().fill("serve-more-files");
  await dialog.getByLabel("Value of MODE").fill("slower");
  await dialog.getByRole("button", { name: "Add variable" }).click();
  await dialog.getByLabel("Name", { exact: true }).last().fill("EXTRA");
  await dialog.getByLabel("Value of EXTRA").fill("x");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(files).toContainText("serve-more-files");
  await expect(session).toContainText(
    "The next agent start takes a changed definition.",
  );

  const openLog = async () => {
    await session.getByRole("button", { name: "Controls for Files" }).click();
    await page.getByRole("menuitem", { name: "View log" }).click();
  };
  await openLog();
  const log = page.getByRole("dialog", { name: "Log of Files" });
  await expect(log).toContainText("FILES_TOKEN has 15 characters");
  await expect(log).toContainText("MODE has 6 characters");
  await expect(log).toContainText("EXTRA has 1 characters");
  await log.getByRole("button", { name: "Close" }).click();
  await expect(log).toHaveCount(0);

  await menu("Files", "Edit");
  await dialog.getByRole("button", { name: "Remove FILES_TOKEN" }).click();
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog).toHaveCount(0);
  await openLog();
  await expect(log).toContainText("MODE has 6 characters");
  await expect(log).not.toContainText("FILES_TOKEN");
  await log.getByRole("button", { name: "Close" }).click();
  await expect(log).toHaveCount(0);

  await session.getByRole("button", { name: "Controls for Files" }).click();
  await page.getByRole("menuitem", { name: "Reconnect" }).click();
  await expect(topic).toContainText("the next request reconnects");
  await expect(session.getByRole("row", { name: /Files/ })).toContainText(
    "Disconnected",
  );

  // Adding says what a command may do, and refuses an ID that is taken.
  await topic.getByRole("button", { name: "Add server" }).click();
  dialog = page.getByRole("dialog", { name: "Add MCP server" });
  await expect(dialog.getByRole("note")).toContainText(
    "This command runs in the container of every project",
  );
  await dialog
    .getByRole("radio", { name: "URL (HTTP)" })
    .check({ force: true });
  await dialog.getByLabel("ID").fill("remote");
  await dialog.getByLabel("URL", { exact: true }).fill("ftp://example.test");
  await dialog.getByRole("button", { name: "Add header" }).click();
  await dialog.getByLabel("Name", { exact: true }).last().fill("Authorization");
  await dialog.getByLabel("Value of Authorization").fill("Bearer never-shown");
  const add = dialog.getByRole("button", { name: "Add", exact: true });
  await add.click();
  await expect(dialog.getByRole("alert")).toContainText("registered already");
  await dialog.getByLabel("ID").fill("search");
  await add.click();
  await expect(dialog.getByRole("alert")).toContainText("http(s) URL");
  await dialog
    .getByLabel("URL", { exact: true })
    .fill("https://example.test/s");
  await add.click();
  await expect(dialog).toHaveCount(0);
  await expect(table.getByRole("row", { name: /search/ })).toContainText(
    "HTTP · https://example.test/s",
  );

  // A project follows the default until it decides.
  const decision = topic.getByRole("combobox", {
    name: "search in this project",
  });
  await expect(decision).toHaveText("Default (off)");
  await decision.click();
  await page.getByRole("option", { name: "On", exact: true }).click();
  await expect(decision).toHaveText("On");
  await expect(session).toContainText("The next agent start adds search.");
  const enabled = table.getByRole("switch", { name: "search on by default" });
  await expect(enabled).not.toBeChecked();
  await decision.click();
  await page.getByRole("option", { name: "Default (off)" }).click();
  await expect(decision).toHaveText("Default (off)");
  await enabled.click();
  await expect(enabled).toBeChecked();
  await expect(decision).toHaveText("Default (on)");

  await menu("search", "Remove");
  await page
    .getByRole("dialog", { name: "Remove MCP server" })
    .getByRole("button", { name: "Remove", exact: true })
    .click();
  await expect(table.getByRole("row", { name: /search/ })).toHaveCount(0);

  expect(replies.length).toBeGreaterThan(5);
  expect(replies.join("\n")).toContain("FILES_TOKEN");
  expect(replies.join("\n")).not.toMatch(/a stored secret|Bearer|never-shown/);
});
