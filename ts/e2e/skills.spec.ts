import { randomBytes } from "node:crypto";
import { readFile } from "node:fs/promises";
import { devices, expect, test, type Page } from "@playwright/test";
import { tarGz } from "../test-support/tar-gz";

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
    .locator("input[multiple]:not([webkitdirectory])")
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

test("a skill is added from an archive and from a URL, and downloaded", async ({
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
  const table = topic.getByRole("table", { name: "Skills", exact: true });
  const dialog = page.getByRole("dialog", { name: "Add skill" });
  const submit = dialog.getByRole("button", { name: "Add skill" });
  const matter = (name: string) =>
    `---\nname: ${name}\ndescription: The ${name} one\n---\n`;
  const upload = async (buffer: Buffer) => {
    await dialog.locator('input[type="file"][accept]').setInputFiles({
      name: "a.tar.gz",
      mimeType: "application/gzip",
      buffer,
    });
  };

  // Which of several is asked, and one that leaves its directory is refused.
  await topic.getByRole("button", { name: "Add skill" }).click();
  await upload(tarGz([{ path: "../SKILL.md", text: matter("outside") }]));
  await expect(dialog.getByRole("alert")).toBeVisible();
  await expect(submit).toBeDisabled();
  await upload(
    tarGz([
      { path: "repo/skills/one/SKILL.md", text: matter("one") },
      { path: "repo/skills/two/SKILL.md", text: matter("two") },
      {
        path: "repo/skills/two/scripts/run.sh",
        text: "#!/bin/sh\necho two\n",
        executable: true,
      },
    ]),
  );
  await expect(dialog).toContainText("sha256:");
  await expect(submit).toBeDisabled();
  await dialog.getByRole("combobox", { name: "Skill in the archive" }).click();
  await page.getByRole("option", { name: "two" }).click();
  await expect(dialog.getByRole("status")).toContainText("two · files: 2");
  await expect(
    dialog.getByRole("listitem").filter({ hasText: "scripts/run.sh" }),
  ).toContainText("Executable");
  await submit.click();
  await expect(dialog).toHaveCount(0);
  const two = table.getByRole("row", { name: /two/ });
  await expect(two).toContainText("The two one");

  await two.getByRole("button", { name: "Controls for two" }).click();
  await expect(
    page.getByRole("menuitem", { name: "Look for an update" }),
  ).toHaveCount(0);
  const downloading = page.waitForEvent("download");
  await page.getByRole("menuitem", { name: "Download" }).click();
  const download = await downloading;
  expect(download.suggestedFilename()).toBe("two.zip");
  const zip = await readFile(await download.path());
  expect(zip.subarray(0, 2).toString()).toBe("PK");
  expect(zip.includes("scripts/run.sh")).toBe(true);

  // The Manager fetches a URL, and nothing is stored before it was shown.
  await topic.getByRole("button", { name: "Add skill" }).click();
  const url = dialog.getByRole("textbox", { name: "Or the URL of an archive" });
  await url.fill("https://localhost/notes.zip");
  await dialog.getByRole("button", { name: "Read" }).click();
  await expect(dialog.getByRole("alert")).toBeVisible();
  await url.fill("https://example.com/notes.zip");
  await url.press("Enter");
  await expect(dialog.getByRole("status")).toContainText("notes · files: 2");
  await expect(dialog).toContainText("Takes notes");
  await submit.click();
  await expect(dialog).toHaveCount(0);
  const notes = table.getByRole("row", { name: /notes/ });
  await expect(notes).toContainText("from https://example.com/notes.zip");

  await notes.getByRole("button", { name: "Controls for notes" }).click();
  await page.getByRole("menuitem", { name: "Look for an update" }).click();
  // That press reads the URL again; storing is another one.
  const update = page.getByRole("dialog", { name: "Look for an update" });
  const address = update.getByRole("textbox", { name: "URL of the archive" });
  await expect(address).toHaveValue("https://example.com/notes.zip");
  await expect(update).toContainText(
    "The URL still has what is in the library.",
  );
  await expect(update.getByRole("button", { name: "Replace" })).toBeDisabled();
  await address.fill("https://example.com/notes.zip?new");
  await update.getByRole("button", { name: "Read" }).click();
  await expect(update).toContainText("The URL has another archive now.");
  await expect(update).toContainText("sha256:");
  await expect(update).toContainText("scripts/note.sh");
  await expect(update).toContainText("Takes better notes");
  await expect(notes).not.toContainText("Takes better notes");
  await update.getByRole("button", { name: "Replace" }).click();
  await expect(update).toHaveCount(0);
  await expect(notes).toContainText("Takes better notes");

  for (const name of ["two", "notes"]) {
    await table.getByRole("button", { name: `Controls for ${name}` }).click();
    await page.getByRole("menuitem", { name: "Remove" }).click();
    await page
      .getByRole("dialog", { name: "Remove skill" })
      .getByRole("button", { name: "Remove", exact: true })
      .click();
    await expect(table.getByRole("row", { name })).toHaveCount(0);
  }
  await page.request.post("/auth/logout", { headers: { Origin: baseURL! } });
});

test("a large skill is sent ahead of what stores it, and too large a one is not", async ({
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
  const table = topic.getByRole("table", { name: "Skills", exact: true });
  const dialog = page.getByRole("dialog", { name: "Add skill" });
  const submit = dialog.getByRole("button", { name: "Add skill" });
  const archives = dialog.locator('input[type="file"][accept]');
  const files = dialog.locator("input[multiple]:not([webkitdirectory])");
  const sent: string[] = [];
  page.on("request", (request) => {
    const method = request.url().split("cxz.SkillService/")[1];
    if (method && request.method() === "POST" && method !== "Watch")
      sent.push(method);
  });
  const big = (path: string, size: number) => ({
    name: path,
    mimeType: "application/octet-stream",
    buffer: randomBytes(size),
  });

  await topic.getByRole("button", { name: "Add skill" }).click();
  await archives.setInputFiles({
    name: "a.zip",
    mimeType: "application/zip",
    buffer: Buffer.alloc(32 * 1024 * 1024 + 1),
  });
  await expect(dialog.getByRole("alert")).toContainText(
    "The archive has 32.1 MiB. One that is uploaded holds at most 32 MiB.",
  );
  await files.setInputFiles([skill("deploy", "Large"), big("x", 16 << 20)]);
  await expect(dialog.getByRole("alert")).toContainText(
    "It has 2 files and 16.1 MiB. A skill holds at most 2,000 files and 16 MiB.",
  );
  expect(sent).toEqual([]);

  // Files, which are packed on the way and no archive afterwards.
  await files.setInputFiles([
    skill("folder", "Large"),
    file("run.sh", "#!/bin/sh\n"),
    big("x", 3 << 20),
  ]);
  await submit.click();
  await expect(dialog).toHaveCount(0);
  const folder = table.getByRole("row", { name: /folder/ });
  await expect(folder).toContainText("Large");
  expect(sent.splice(0)).toEqual(["Upload", "Add"]);
  await folder.getByRole("button", { name: "Controls for folder" }).click();
  await page.getByRole("menuitem", { name: "Edit files" }).click();
  const editor = page.getByRole("dialog", { name: "Files of folder" });
  await editor.getByRole("combobox", { name: "Files" }).click();
  await page.getByRole("option", { name: "run.sh" }).click();
  await expect(
    editor.getByRole("switch", { name: "Executable" }),
  ).toBeChecked();
  await editor.getByRole("button", { name: "Close" }).click();
  await expect(editor).toHaveCount(0);

  // An archive goes once, for looking at it and for storing it.
  sent.length = 0;
  await topic.getByRole("button", { name: "Add skill" }).click();
  await archives.setInputFiles({
    name: "a.tar.gz",
    mimeType: "application/gzip",
    buffer: tarGz([
      {
        path: "SKILL.md",
        text: "---\nname: packed\ndescription: Packed\n---\n",
      },
      { path: "x", text: randomBytes(9 << 20).toString("base64") },
    ]),
  });
  await expect(dialog.getByRole("status")).toContainText("packed · files: 2");
  await submit.click();
  await expect(dialog).toHaveCount(0);
  await expect(table.getByRole("row", { name: /packed/ })).toBeVisible();
  expect(sent).toEqual(["Upload", "Inspect", "Add"]);

  for (const name of ["folder", "packed"]) {
    await table.getByRole("button", { name: `Controls for ${name}` }).click();
    await page.getByRole("menuitem", { name: "Remove" }).click();
    await page
      .getByRole("dialog", { name: "Remove skill" })
      .getByRole("button", { name: "Remove", exact: true })
      .click();
    await expect(table.getByRole("row", { name })).toHaveCount(0);
  }
  await page.request.post("/auth/logout", { headers: { Origin: baseURL! } });
});
