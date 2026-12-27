import { expect, test } from "@playwright/test";

test("every way a node can be is told, with what can be done", async ({
  page,
}) => {
  await page.goto("/iframe.html?id=hub-updates-of-nodes--nodes&viewMode=story");
  const row = (name: string) =>
    page.getByRole("row", { name: new RegExp(`^${name}`) });
  for (const [name, says] of Object.entries({
    ready: "2 projects run another build",
    "in-a-turn": "waiting for 2 turns",
    "being-updated": "being updated",
    away: "once it attaches",
    done: "v1.3.0 updated",
    "put-back": "it did not start",
    "by-itself": "Updates by itself",
    kept: "Kept at v1.2.0",
    old: "This node is too old to be updated from the hub",
    cluster: "Managed by its deployment",
    new: "not known yet",
    theirs: "bob@example.com",
  }))
    await expect(row(name)).toContainText(says);
  for (const name of ["being-updated", "by-itself", "kept", "old", "cluster"])
    await expect(row(name).getByRole("button")).toHaveCount(0);

  await page.getByRole("button", { name: "Update all of mine" }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Update", exact: true })
    .click();
  await expect(page.getByText(/^old:/)).toContainText("too old to be updated");
});

test("the table fits a narrow window", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 900 });
  await page.goto("/iframe.html?id=hub-updates-of-nodes--nodes&viewMode=story");
  await expect(page.getByRole("table")).toBeVisible();
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBe(true);
});
