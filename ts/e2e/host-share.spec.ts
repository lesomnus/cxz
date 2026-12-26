import { devices, expect, test, type Page } from "@playwright/test";

test.use({
  ...devices["Desktop Chrome"],
  viewport: { width: 1280, height: 900 },
  permissions: ["clipboard-read", "clipboard-write"],
});

async function open(page: Page, baseURL: string) {
  await page.request.post("/auth/login", {
    headers: { Origin: new URL(baseURL).origin },
    data: { token: "a".repeat(32) },
  });
  await page.goto("/setting/installation");
  return page.getByRole("region", { name: "Files for agents", exact: true });
}

test("a shared file is written, mapped, and taken away again", async ({
  baseURL,
  page,
}) => {
  const section = await open(page, baseURL!);
  await expect(section).toContainText("No shared files.");
  const dialog = page.getByRole("dialog");

  await section.getByRole("button", { name: "New file" }).click();
  await dialog.getByLabel("Path in the shared directory").fill("../outside");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog.getByRole("alert")).toContainText("relative file");
  await dialog
    .getByLabel("Path in the shared directory")
    .fill("notes/STYLE.md");
  await page.evaluate(() =>
    navigator.clipboard.writeText("Write short sentences.\n"),
  );
  await dialog.getByRole("textbox", { name: "Contents" }).press("Control+v");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog).toHaveCount(0);
  const files = section.getByRole("list", { name: "Shared files" });
  const file = files.getByRole("listitem", { name: "notes/STYLE.md" });
  await expect(file).toContainText("23 bytes · Not copied by any mapping");

  await section.getByRole("button", { name: "Add mapping" }).click();
  await dialog
    .getByLabel("File or directory in the shared directory")
    .fill("missing");
  await dialog
    .getByLabel("Destination in the container")
    .fill("${AGENT_CONFIG_DIR}/STYLE.md");
  await dialog.getByLabel("Agent").selectOption("claude");
  await dialog.getByRole("button", { name: "Add" }).click();
  await expect(dialog.getByRole("alert")).toContainText("no such file");
  await dialog
    .getByLabel("File or directory in the shared directory")
    .fill("notes/STYLE.md");
  await dialog.getByRole("button", { name: "Add" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(file).toContainText("Copied to agents");
  const mapping = section
    .getByRole("list", { name: "Mappings" })
    .getByRole("listitem");
  await expect(mapping).toContainText("${CXZ_SHARE_DIR}/notes/STYLE.md");
  await expect(mapping).toContainText("claude");

  // The mapping would have nothing to copy.
  await file.getByRole("button", { name: "Delete notes/STYLE.md" }).click();
  await dialog.getByRole("button", { name: "Delete" }).click();
  await expect(dialog.getByRole("alert")).toContainText(
    "remove the mapping first",
  );
  await dialog.getByRole("button", { name: "Cancel" }).click();

  // Somebody else edits it while it is open here.
  await file.getByRole("button", { name: "Edit notes/STYLE.md" }).click();
  await expect(dialog.locator(".view-lines")).toContainText("short sentences");
  const status = await page.evaluate(async () => {
    const { files } = await (await fetch("/host/share")).json();
    const { path, revision } = files[0];
    const answer = await fetch("/host/share/file", {
      method: "PUT",
      body: JSON.stringify({ path, revision, data: btoa("theirs") }),
    });
    return answer.status;
  });
  expect(status).toBe(200);
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog.getByRole("alert")).toContainText("has changed");
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(file).toContainText("6 bytes");

  await mapping.getByRole("button").click();
  await dialog.getByRole("button", { name: "Remove" }).click();
  await expect(section).toContainText("No mappings.");
  await file.getByRole("button", { name: "Delete notes/STYLE.md" }).click();
  await dialog.getByRole("button", { name: "Delete" }).click();
  await expect(section).toContainText("No shared files.");
});

test("while changes are off, shared files are read-only and come with commands", async ({
  baseURL,
  page,
}) => {
  await page.route("**/host/", (route) =>
    route.fulfill({
      json: { changes: false, host: "ready", topics: ["share"] },
    }),
  );
  await page.route("**/host/share", (route) =>
    route.fulfill({
      json: {
        files: [{ path: "a.md", size: 3, revision: "r", mapped: true }],
        mappings: [
          {
            src: "/home/me/x",
            dst: "/etc/x",
            shared: false,
            error: "source /home/me/x: gone",
          },
        ],
        revision: "r",
        limit: 1,
      },
    }),
  );
  const section = await open(page, baseURL!);
  await expect(section).toContainText("Outside the shared directory");
  await expect(section).toContainText("gone");
  await expect(
    section.getByRole("list", { name: "Host commands" }).locator("code"),
  ).toHaveCount(3);
  await expect(
    section.getByRole("button", { name: /^(Edit|Delete|New|Add|Remove|Pub)/ }),
  ).toHaveCount(0);
});
