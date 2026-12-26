import { devices, expect, test, type Page } from "@playwright/test";

// A real library behind the fixture's Manager; see internal/webui/browser_test.go.
test.use({
  ...devices["Desktop Chrome"],
  viewport: { width: 1280, height: 900 },
  permissions: ["clipboard-read", "clipboard-write"],
});

const file = (name: string, text: string) => ({
  name,
  mimeType: "text/plain",
  buffer: Buffer.from(text),
});
const skill = (name: string, text: string, more = "") =>
  file("SKILL.md", `---\nname: ${name}\ndescription: ${text}\n${more}---\n`);

async function add(page: Page, files: ReturnType<typeof file>[]) {
  await page.getByRole("button", { name: "Add skill" }).click();
  const dialog = page.getByRole("dialog", { name: "Add skill" });
  await dialog
    .locator('input[type="file"]:not([webkitdirectory])')
    .setInputFiles(files);
  await expect(dialog.getByRole("status")).toContainText(
    `files: ${files.length}`,
  );
  return dialog;
}

test("a skill is added, edited, decided for a project and removed", async ({
  page,
  baseURL,
}) => {
  const auth = await page.request.post("/auth/login", {
    headers: { Origin: baseURL! },
    data: { token: "a".repeat(32) },
  });
  expect(auth.ok()).toBe(true);
  await page.goto("/setting/skill");
  const topic = page.getByRole("region", { name: "Skills", exact: true });
  await expect(topic).toContainText("No skills yet.");

  let dialog = await add(page, [
    skill("deploy", "Ships it", "allowed-tools: WebFetch\n"),
    file("run.sh", "#!/bin/sh\n"),
  ]);
  await dialog.getByRole("button", { name: "Add skill" }).click();
  await expect(dialog).toHaveCount(0);
  const row = topic
    .getByRole("table", { name: "Skills", exact: true })
    .getByRole("row", { name: /deploy/ });
  await expect(row).toContainText(
    "left out for Claude: allowed-tools · Ships it",
  );
  const enabled = row.getByRole("switch");
  await expect(enabled).not.toBeChecked();

  // What a project sees follows the default until it decides.
  const project = topic.getByRole("combobox", {
    name: "deploy in this project",
  });
  await expect(project).toHaveText("Default (off)");
  await enabled.click();
  await expect(enabled).toBeChecked();
  await expect(project).toHaveText("Default (on)");
  const decide = async (name: string) => {
    await project.click();
    await page.getByRole("option", { name, exact: true }).click();
    await expect(project).toHaveText(name);
  };
  await decide("Off");
  await enabled.click();
  await expect(enabled).not.toBeChecked();
  await decide("On");
  await page.reload();
  await expect(project).toHaveText("On");
  await decide("Default (off)");

  // An edit keeps what is not touched, the executable bit too.
  await row.getByRole("button", { name: "Controls for deploy" }).click();
  await page.getByRole("menuitem", { name: "Edit files" }).click();
  dialog = page.getByRole("dialog", { name: "Files of deploy" });
  const source = dialog.getByRole("textbox", { name: "SKILL.md" });
  await expect(dialog.locator(".monaco-editor")).toBeVisible();
  await page.evaluate(() =>
    navigator.clipboard.writeText(
      "---\nname: deploy\ndescription: Ships it twice\n---\n",
    ),
  );
  await source.press("Control+a");
  await source.press("Control+v");
  await dialog.getByRole("combobox", { name: "Files" }).click();
  await page.getByRole("option", { name: "run.sh" }).click();
  await expect(
    dialog.getByRole("switch", { name: "Executable" }),
  ).toBeChecked();
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(row).toContainText("Ships it twice");

  // A name the library does not take is refused, and the draft stays.
  await row.getByRole("button", { name: "Controls for deploy" }).click();
  await page.getByRole("menuitem", { name: "Edit files" }).click();
  await expect(dialog.locator(".monaco-editor")).toBeVisible();
  await page.evaluate(() => navigator.clipboard.writeText("# Nothing\n"));
  await source.press("Control+a");
  await source.press("Control+v");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog.getByRole("alert")).toBeVisible();
  await expect(dialog.locator(".view-lines")).toContainText("Nothing");
  await dialog.getByRole("button", { name: "Discard changes" }).click();
  await expect(dialog).toHaveCount(0);

  dialog = await add(page, [skill("deploy", "Another")]);
  await expect(dialog).toContainText("deploy is in the library already.");
  await dialog.getByRole("button", { name: "Replace" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(row).toContainText("Another");

  await row.getByRole("button", { name: "Controls for deploy" }).click();
  await page.getByRole("menuitem", { name: "Remove" }).click();
  await page
    .getByRole("dialog", { name: "Remove skill" })
    .getByRole("button", { name: "Remove", exact: true })
    .click();
  await expect(topic).toContainText("No skills yet.");
});

test("what a repository brings is listed, and switched off for a project", async ({
  page,
  baseURL,
}) => {
  const auth = await page.request.post("/auth/login", {
    headers: { Origin: baseURL! },
    data: { token: "a".repeat(32) },
  });
  expect(auth.ok()).toBe(true);
  await page.goto("/setting/skill");
  const list = page.getByRole("table", { name: "From the repository" });
  await expect(list.getByRole("row", { name: /CLAUDE\.md/ })).toContainText(
    "Yes",
  );
  const shadowed = list.getByRole("row", { name: /review/ });
  await expect(shadowed).toContainText("a skill in the library has the name");
  await expect(shadowed).toContainText("Shadowed");
  await expect(list.getByRole("row", { name: /scout/ })).toContainText(
    "it leads outside the workspace",
  );

  const byDefault = list.getByRole("switch", {
    name: "Repository instructions on by default",
  });
  const project = list.getByRole("combobox", {
    name: "Repository instructions in this project",
  });
  await expect(byDefault).toBeChecked();
  await expect(project).toHaveText("Default (on)");
  await project.click();
  await page.getByRole("option", { name: "Off", exact: true }).click();
  await expect(project).toHaveText("Off");
  await expect(shadowed).toHaveCount(0);
  await page.reload();
  await expect(project).toHaveText("Off");
  await byDefault.click();
  await expect(byDefault).not.toBeChecked();
  await project.click();
  await page.getByRole("option", { name: "Default (off)" }).click();
  await expect(project).toHaveText("Default (off)");
  await byDefault.click();
  await expect(shadowed).toHaveCount(1);
});
