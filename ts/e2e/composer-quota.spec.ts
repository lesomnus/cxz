import { expect, type Page } from "@playwright/test";
import { test } from "../test-support/signed-in";

const start = Date.parse("2026-01-01T00:00:00Z");

async function openConversation(page: Page) {
  await page.clock.install({ time: start });
  const usage = {
    rate_limits: {
      five_hour: { utilization: 100, resets_at: start / 1000 + 600 },
      seven_day: { utilization: 40, resets_at: start / 1000 + 1200 },
    },
  };
  await page.route("**/cxz.SessionService/Transcript", (route) =>
    route.fulfill({
      json: {
        events: [
          {
            seq: "1",
            kind: "input",
            text: "Hello",
            runId: "run",
            timeMs: String(start),
          },
        ],
        metadata: [
          {
            seq: "2",
            kind: "usage",
            text: "get_usage",
            runId: "run",
            timeMs: String(start),
            payload: Buffer.from(JSON.stringify(usage)).toString("base64"),
          },
        ],
        snapshotSeq: "3",
      },
    }),
  );
  // No event arrives after the snapshot.
  await page.route("**/cxz.SessionService/Rows", () => {});
  await page.goto("/session/demo-chat");
  const quota = page.locator(".quota-dots");
  await expect(quota).toHaveAccessibleName("Remaining quota 0%");
  return quota;
}

test("the composer drops a quota at its reset without a new event", async ({
  page,
}) => {
  const quota = await openConversation(page);
  await page.clock.pauseAt(start + 599_999);
  await expect(quota).toHaveAccessibleName("Remaining quota 0%");
  await page.clock.runFor(1);
  await expect(quota).toHaveAccessibleName("Remaining quota 60%");
  await quota.locator("..").focus();
  const rows = page.getByRole("tooltip").getByRole("row");
  await expect(rows.nth(0).getByRole("cell").last()).toHaveText("—");
  await expect(rows.nth(1).getByRole("cell").last()).toHaveText("60%");
  await page.clock.runFor(600_000);
  await expect(quota).toHaveAccessibleName("Remaining quota not reported");
  await expect(rows.nth(1).getByRole("cell").last()).toHaveText("—");
});

test("the composer drops a quota that reset while the tab was away", async ({
  page,
}) => {
  const quota = await openConversation(page);
  // The clock moves on without the timers, as in a suspended machine.
  await page.clock.setSystemTime(start + 700_000);
  await expect(quota).toHaveAccessibleName("Remaining quota 0%");
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(quota).toHaveAccessibleName("Remaining quota 60%");
});
