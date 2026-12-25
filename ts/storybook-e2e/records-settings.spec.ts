import { expect, test } from "@playwright/test";

const open = (page: import("@playwright/test").Page, story: string) =>
  page.goto(
    `/iframe.html?id=features-session-records--${story}&viewMode=story`,
  );

test("each state of the record limits says what it is", async ({ page }) => {
  for (const [story, text] of [
    ["default", "Tool input and output"],
    ["loading", "Loading…"],
    ["read-failed", "The Manager is not reachable."],
    ["older-manager", "Update cxz there."],
    ["partly-applied", "website: its runtime is older"],
  ] as const) {
    await open(page, story);
    await expect(
      page.getByRole("region", { name: "Session records", exact: true }),
    ).toContainText(text);
  }
  await open(page, "save-failed");
  await expect(page.getByRole("dialog")).toContainText("The disk is full.");
});
