import { randomBytes } from "node:crypto";
import { expect, test } from "@playwright/test";
import { tarGz } from "../test-support/tar-gz";
import { reset, signIn } from "./hub.ts";

test.beforeEach(({ request }) => reset(request));

// A real hub and a real gateway attached to it, in front of a real skill library.
// Only the Manager around that library is missing.
test("a skill kept at the hub is on the node, and an edit there is not replaced", async ({
  page,
  request,
}) => {
  // It waits for the hub to look at the node several times over.
  test.setTimeout(60_000);
  const held = async () => (await request.get("/fixture/skills")).json();
  const skill = (name: string, text: string) => ({
    name: "SKILL.md",
    mimeType: "text/markdown",
    buffer: Buffer.from(`---\nname: ${name}\ndescription: ${text}\n---\n`),
  });
  await signIn(page);
  const section = page.getByRole("region", { name: "Your skills" });
  await expect(section).toContainText("No skills yet.");

  // From the page: only a browser sends a Secure cookie to a loopback address.
  const node = await page.evaluate(async () => {
    const made = await fetch("/hub/nodes", {
      method: "POST",
      body: JSON.stringify({ name: "box" }),
    });
    return made.json();
  });
  const joined = await request.post("/attach/join", {
    headers: { Authorization: `Bearer ${node.join_token}` },
  });
  const { token } = await joined.json();
  await request.post("/fixture/edit", {
    form: { name: "notes", text: "from-the-box" },
  });

  // Added while the node is away, and there once it attaches.
  const dialog = page.getByRole("dialog");
  const add = async (text: string) => {
    await section.getByRole("button", { name: "Add skill" }).click();
    await dialog
      .locator("input[multiple]:not([webkitdirectory])")
      .setInputFiles([skill("review", text)]);
    await expect(dialog.getByRole("status")).toContainText("review · files: 1");
  };
  await add("one");
  await dialog.getByRole("button", { name: "Add skill" }).click();
  const mine = section.getByRole("table", { name: "Your skills" });
  const review = mine.getByRole("row", { name: /review/ });
  await expect(review).toContainText("box: once it attaches");
  await request.post("/fixture/attach", { form: { credential: token } });
  await expect(review.getByText("synced", { exact: true })).toBeVisible({
    timeout: 15_000,
  });
  expect(await held()).toEqual({
    review: "one false",
    notes: "from-the-box false",
  });
  await review.getByRole("switch").click();
  await expect.poll(held).toMatchObject({ review: "one true" });

  // What only the node has is taken up when asked to.
  const local = section.getByRole("table", { name: "Skills on one node only" });
  await local.getByRole("button", { name: "Controls for notes" }).click();
  await page.getByRole("menuitem", { name: "Keep at the hub" }).click();
  await expect(mine.getByRole("row", { name: /notes/ })).toContainText(
    "synced",
  );
  await expect(local).toHaveCount(0);

  // Edited on the node: told, not replaced, until somebody says so.
  await request.post("/fixture/edit", {
    form: { name: "review", text: "edited" },
  });
  const conflict = review.getByRole("button", { name: "box: changed there" });
  await expect(conflict).toBeVisible({ timeout: 15_000 });
  await add("two");
  await expect(dialog).toContainText("The hub already has review");
  await dialog.getByRole("button", { name: "Replace" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(conflict).toBeVisible();
  expect(await held()).toMatchObject({ review: "edited true" });
  await conflict.click();
  await dialog.getByRole("button", { name: "Keep the node's" }).click();
  await review.getByRole("button", { name: "box: keeps its own" }).click();
  await dialog.getByRole("button", { name: "Use the hub's version" }).click();
  await expect(review.getByText("synced", { exact: true })).toBeVisible();
  expect(await held()).toMatchObject({ review: "two true" });
  await expect(dialog).toHaveCount(0);

  await review.getByRole("button", { name: "Controls for review" }).click();
  await page.getByRole("menuitem", { name: "Remove" }).click();
  await dialog.getByRole("button", { name: "Remove", exact: true }).click();
  await expect(review).toHaveCount(0);
  await expect.poll(held).toEqual({ notes: "from-the-box false" });

  // An archive goes the same way, with its scripts, and comes back as a zip. This
  // one is more than a request or a call to the node has room for.
  await section.getByRole("button", { name: "Add skill" }).click();
  await expect(dialog.getByLabel("Or the URL of an archive")).toHaveCount(0);
  await dialog.locator('input[type="file"][accept]').setInputFiles({
    name: "packed.tgz",
    mimeType: "application/gzip",
    buffer: tarGz([
      {
        path: "packed/SKILL.md",
        text: "---\nname: packed\ndescription: from-an-archive\n---\n",
      },
      { path: "packed/run.sh", text: "#!/bin/sh\n", executable: true },
      { path: "packed/x", text: randomBytes(9 << 20).toString("base64") },
    ]),
  });
  await expect(dialog.getByRole("status")).toContainText("packed · files: 3");
  await dialog.getByRole("button", { name: "Add skill" }).click();
  const packed = mine.getByRole("row", { name: /packed/ });
  await expect(packed).toContainText("synced", { timeout: 15_000 });
  expect(await held()).toMatchObject({ packed: "from-an-archive false" });
  await packed.getByRole("button", { name: "Controls for packed" }).click();
  const downloading = page.waitForEvent("download");
  await page.getByRole("menuitem", { name: "Download" }).click();
  expect((await downloading).suggestedFilename()).toBe("packed.zip");
  await packed.getByRole("button", { name: "Controls for packed" }).click();
  await page.getByRole("menuitem", { name: "Remove" }).click();
  await dialog.getByRole("button", { name: "Remove", exact: true }).click();
  await expect(packed).toHaveCount(0);
  await expect.poll(held).toEqual({ notes: "from-the-box false" });

  // On the node's own page, what the hub keeps is the hub's to change.
  await add("three");
  await dialog.getByRole("button", { name: "Add skill" }).click();
  await expect(review.getByText("synced", { exact: true })).toBeVisible({
    timeout: 15_000,
  });
  await request.post("/fixture/edit", { form: { name: "own", text: "mine" } });
  await page.goto(`/setting/skill?conn=${node.id}`);
  const library = page.getByRole("table", { name: "Skills", exact: true });
  const kept = library.getByRole("row", { name: /review/ });
  await expect(kept).toContainText("kept at the hub");
  await expect(kept.getByRole("switch")).toBeDisabled();
  await kept.getByRole("button", { name: "Controls for review" }).click();
  await expect(page.getByRole("menuitem")).toHaveText([
    "View files",
    "Download",
  ]);
  await page.keyboard.press("Escape");
  await expect(
    library.getByRole("row", { name: /own/ }).getByRole("switch"),
  ).toBeEnabled();
});
