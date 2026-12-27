import { expect, test, type Page } from "@playwright/test";

async function open(page: Page, story: string) {
  await page.goto(
    `/iframe.html?id=settings-skills-add-or-update--${story}&viewMode=story`,
  );
  const dialog = page.getByRole("dialog");
  await expect(dialog).toBeVisible();
  return {
    dialog,
    replace: dialog.getByRole("button", { name: "Replace" }),
  };
}

for (const width of [390, 1280])
  test(`an update is looked for as the dialog opens, at ${width}px`, async ({
    page,
  }, info) => {
    await page.setViewportSize({ width, height: 844 });
    await page.emulateMedia({ reducedMotion: "reduce" });
    const { dialog, replace } = await open(page, "update-found");
    await expect(dialog).toContainText("The URL has another archive now.");
    await expect(dialog).toContainText(`sha256:${"b".repeat(64)}`);
    await expect(dialog.getByRole("list", { name: "Files" })).toContainText(
      "scripts/run.sh",
    );
    await expect(replace).toBeEnabled();
    await page.screenshot({ path: info.outputPath("skill-update.png") });
  });

test("the same archive is said to be the same and cannot be stored", async ({
  page,
}) => {
  const { dialog, replace } = await open(page, "no-update");
  await expect(dialog).toContainText(
    "The URL still has what is in the library.",
  );
  await expect(replace).toBeDisabled();
});

test("a URL that does not answer is reported, and a read can be tried again", async ({
  page,
}) => {
  const { dialog } = await open(page, "update-failed");
  await expect(dialog.getByRole("alert")).toContainText("404");
  await expect(dialog.getByRole("button", { name: "Read" })).toBeEnabled();
});

test("the answer about a URL that was edited since is not shown", async ({
  page,
}) => {
  const { dialog } = await open(page, "update-reading");
  await expect(dialog.getByRole("status")).toContainText("Reading");
  await dialog.getByRole("textbox").press("End");
  await dialog.getByRole("textbox").pressSequentially("?new");
  await expect(dialog.getByRole("status")).toHaveCount(0);
  await expect(dialog.getByRole("button", { name: "Read" })).toBeEnabled();
});
