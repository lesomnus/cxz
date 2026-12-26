import { expect, test, type Page } from "@playwright/test";

async function open(page: Page, story: string) {
  await page.clock.setFixedTime(new Date("2026-11-01T18:00:00Z"));
  await page.goto(
    `/iframe.html?id=accounts-all-connections--${story}&viewMode=story`,
  );
  return page.getByRole("region", { name: "Usage of all connections" });
}
const connection = (page: Page, name: string) =>
  page
    .getByRole("table", { name: "Usage by connection" })
    .getByRole("row", { name: new RegExp(`^${name}`) });

test("connections are totalled, and accounts without a profile key are not", async ({
  page,
}) => {
  const report = await open(page, "complete");
  const recent = report.getByRole("region", { name: "Recent 30 days" });
  // 12 turns on local and three times that on west.
  await expect(recent.getByLabel("48", { exact: true }).first()).toBeVisible();
  await expect(report.getByText(/Partial total/)).toHaveCount(0);
  await expect(
    connection(page, "local").getByLabel("12", { exact: true }),
  ).toBeVisible();
  await expect(
    connection(page, "west").getByLabel("36", { exact: true }),
  ).toBeVisible();
  const accounts = page.getByRole("table", { name: "Usage by account" });
  await expect(accounts.getByRole("row", { name: /^Work/ })).toHaveCount(2);

  // A day is the sum of that day on each connection.
  await report
    .getByRole("button", { name: "2026-10-31 (UTC): 8 finished turns" })
    .click();
  await expect(
    report
      .getByRole("region", { name: "Daily statistics" })
      .getByLabel("3200", { exact: true }),
  ).toBeVisible();
});

test("an installation reached by two addresses is counted once", async ({
  page,
}) => {
  const report = await open(page, "same-installation");
  const recent = report.getByRole("region", { name: "Recent 30 days" });
  await expect(recent.getByLabel("48", { exact: true }).first()).toBeVisible();
  const west = connection(page, "west, east");
  await expect(west).toContainText("The same installation, counted once");
  await expect(west.getByLabel("36", { exact: true })).toBeVisible();
  await expect(
    page
      .getByRole("table", { name: "Usage by connection" })
      .locator("tbody tr"),
  ).toHaveCount(2);
  // Its accounts are listed once too.
  await expect(
    page
      .getByRole("table", { name: "Usage by account" })
      .getByRole("row", { name: /^Work/ }),
  ).toHaveCount(2);
  await expect(report.getByText(/Without an installation ID/)).toHaveCount(0);
});

test("managers without an ID are counted for each connection, and it says so", async ({
  page,
}) => {
  const report = await open(page, "old-managers");
  await expect(
    report.getByText("Without an installation ID: local, west, east."),
  ).toBeVisible();
  await expect(
    report
      .getByRole("region", { name: "Recent 30 days" })
      .getByLabel("84", { exact: true })
      .first(),
  ).toBeVisible();
  await expect(connection(page, "east")).toBeVisible();
});

test("reasons for a partial total fit a phone without scrolling sideways", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const report = await open(page, "partial");
  await expect(
    report.getByText(
      "Partial total: 1 of 3 connections. Not counted: west, box.",
    ),
  ).toBeVisible();
  for (const [name, text] of [
    ["box", /^Unavailable: This connection's gateway is not attached/],
    ["west", /^Unavailable: Conversation statistics temporarily/],
  ] as const) {
    const box = await connection(page, name).getByText(text).boundingBox();
    expect(box!.x + box!.width).toBeLessThanOrEqual(390);
  }
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(390);
});
