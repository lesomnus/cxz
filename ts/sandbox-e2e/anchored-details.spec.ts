import { expect, test, devices } from "@playwright/test";

test.use({
  ...devices["Desktop Chrome"],
  viewport: { width: 1440, height: 1000 },
});

test("event details grow only the trigger's exterior, toggle and replace in place, and dismiss from the transcript", async ({
  page,
}) => {
  await page.goto("/sandbox.html#/session/session-5");
  const trigger = page.locator(".detail-anchor").last();
  await expect(trigger).toContainText("Simulated usage limit", {
    timeout: 45000,
  });
  const pane = page.locator(".transcript");
  const geometry = await pane.evaluate((el) => ({
    top: el.scrollTop,
    height: el.scrollHeight,
  }));
  const before = await trigger.boundingBox();
  const text = await trigger.locator(".button-content").boundingBox();
  await trigger.click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await trigger.dblclick();
  const card = page.getByRole("dialog");
  await expect(card).toHaveCSS("opacity", "1");
  await expect(trigger).toHaveAttribute("aria-expanded", "true");
  await expect(trigger).toBeFocused();
  await expect(
    card.getByRole("button", { name: "Close details", exact: true }),
  ).toHaveCount(0);
  await expect(card.locator(".card-heading")).toHaveCount(0);
  await expect(card).toHaveCSS("border-top-left-radius", "0px");
  await expect(card.locator(".monaco-editor")).toBeVisible();
  const initialHeight = (await card.boundingBox())!.height;
  await card.getByRole("tab", { name: "Result", exact: true }).click();
  expect((await card.boundingBox())!.height).toBeCloseTo(initialHeight, 0);
  await expect(card.locator(".view-lines")).toContainText("usageLimitExceeded");
  await expect(card.locator(".detail-editor")).toHaveAttribute(
    "data-language",
    "json",
  );
  await expect(card.locator(".monaco-editor textarea")).toHaveJSProperty(
    "readOnly",
    true,
  );
  await expect
    .poll(() =>
      card
        .locator(".view-line span span")
        .evaluateAll(
          (tokens) =>
            new Set(tokens.map((token) => getComputedStyle(token).color)).size,
        ),
    )
    .toBeGreaterThan(1);
  const bounds = (await card.boundingBox())!;
  expect(bounds.x).toBe(before!.x - 4);
  expect(bounds.width).toBe(before!.width + 8);
  expect(bounds.y).toBeCloseTo(before!.y + before!.height - 4, 0);
  expect(await trigger.boundingBox()).toEqual(before);
  await expect
    .poll(() => trigger.locator(".button-content").boundingBox())
    .toEqual(text);
  expect(
    await pane.evaluate((el) => ({
      top: el.scrollTop,
      height: el.scrollHeight,
    })),
  ).toEqual(geometry);
  const hit = await trigger.evaluate((el) => {
    const rect = el.getBoundingClientRect();
    const target = document.elementFromPoint(
      rect.x + rect.width / 2,
      rect.bottom + 2,
    );
    return (
      target === el ||
      (!!target && el.contains(target)) ||
      !!target?.closest(".anchored-detail")
    );
  });
  expect(hit).toBe(true);
  const tabs = (await card.locator(".detail-tab-bar").boundingBox())!;
  const editor = (await card.locator(".detail-editor").boundingBox())!;
  expect(tabs.y).toBeGreaterThan(before!.y + before!.height + 4);
  expect(editor.y).toBeGreaterThan(tabs.y + tabs.height);
  // Monaco may replace its lines between finding the last one and measuring it.
  await expect
    .poll(() =>
      card.locator(".detail-editor").evaluate((el) => {
        const last = [...el.querySelectorAll(".view-line")].at(-1);
        if (!last) return 0;
        return (
          el.getBoundingClientRect().bottom -
          last.getBoundingClientRect().bottom
        );
      }),
    )
    .toBeGreaterThan(24);
  await card.locator(".view-lines").click();
  await expect(card).toBeVisible();
  await page.screenshot({ path: "test-results/anchored-details-desktop.png" });
  // The closing transition can finish between the two pointer clicks.
  await trigger.dblclick({ delay: 220 });
  await expect(card).toHaveCount(0);
  await trigger.press("Enter");
  await expect(card).toBeVisible();
  // Important errors stay in the transcript; ordinary tasks live in WorkDialog.
  await expect(page.locator(".detail-anchor")).toHaveCount(1);
  const column = (await page.locator(".transcript-content").boundingBox())!;
  const view = (await pane.boundingBox())!;
  await page.mouse.click(column.x - 16, view.y + 30);
  await expect(card).toHaveCount(0);
  await expect(trigger).toHaveAttribute("aria-expanded", "false");
  await trigger.dblclick();
  await expect(card).toHaveCSS("opacity", "1");
  // A body click closes details without restoring focus to their source.
  await page.locator(".response .markdown p").first().click();
  await expect(card).toHaveCount(0);
  await page.setViewportSize({ width: 390, height: 844 });
  await trigger.dblclick();
  await expect(card).toHaveCSS("opacity", "1");
  const mobile = (await card.boundingBox())!;
  expect(mobile.x).toBeGreaterThanOrEqual(0);
  expect(mobile.x + mobile.width).toBeLessThanOrEqual(390);
  expect(mobile.y + mobile.height).toBeLessThanOrEqual(844);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(
    390,
  );
  await page.screenshot({ path: "test-results/anchored-details-mobile.png" });
  await page.keyboard.press("Escape");
  await expect(card).toHaveCount(0);
  await expect(trigger).toBeFocused();
});

test("grouped tool details fit short viewports and isolate editor scrolling", async ({
  page,
}) => {
  // A short conversation leaves less room than this tool's combined details.
  await page.setViewportSize({ width: 1440, height: 360 });
  await page.goto("/sandbox.html#/session/session-3");
  const input = page.getByRole("textbox", { name: "Message", exact: true });
  await expect(input).toBeVisible({ timeout: 45000 });
  await input.fill("Inspect this work");
  await page.getByRole("button", { name: "Send", exact: true }).click();
  await expect(page.locator(".conversation")).toHaveAttribute(
    "aria-description",
    /idle/,
  );
  await page
    .locator("[data-work-summary]")
    .getByRole("button", { name: "View details", exact: true })
    .last()
    .click();
  const dialog = page.getByRole("dialog", { name: "Tasks between responses" });
  const tool = dialog.locator(".tool-activity").last();
  await expect(tool).toHaveAttribute("data-state", "completed");
  // In the drawer the time is part of the row, above its summary, rather than
  // a tooltip that appears on hover.
  const timestamp = tool.locator("time[datetime]");
  await expect(timestamp).toBeVisible();
  await tool.hover();
  await expect(dialog.locator(".event-time-tooltip")).toHaveCount(0);
  const recorded = await timestamp.getAttribute("datetime");
  expect(Math.abs(Date.now() - Date.parse(recorded!))).toBeLessThan(60_000);
  const timeBounds = (await timestamp.boundingBox())!;
  const toolBounds = (await tool.boundingBox())!;
  const summaryBounds = (await tool
    .locator(".activity-card-content")
    .boundingBox())!;
  expect(timeBounds.x).toBeGreaterThanOrEqual(toolBounds.x);
  expect(timeBounds.x + timeBounds.width).toBeLessThanOrEqual(
    toolBounds.x + toolBounds.width,
  );
  expect(timeBounds.y + timeBounds.height).toBeLessThanOrEqual(summaryBounds.y);
  await page.mouse.move(0, 0);
  await expect(page.locator(".conversation")).toHaveAttribute(
    "aria-description",
    /idle/,
  );
  await tool.click();
  const card = dialog.getByRole("region", { name: "Task details" });
  await expect(card).toBeVisible();
  const bounds = (await card.boundingBox())!;
  expect(bounds.y + bounds.height).toBeLessThanOrEqual(360);
  const inputTab = card.getByRole("tab", { name: "Input", exact: true });
  await expect(inputTab).toHaveAttribute("aria-selected", "true");
  await inputTab.press("End");
  await expect(
    card.getByRole("tab", { name: "Result", exact: true }),
  ).toHaveAttribute("aria-selected", "true");
  await expect(card.locator(".monaco-editor")).toBeVisible();
  expect((await card.boundingBox())!.height).toBeCloseTo(bounds.height, 0);
  const pane = page.locator(".transcript");
  const top = await pane.evaluate((el) => el.scrollTop);
  // The drawer's list and details each scroll on their own.
  const drawerScroll = () =>
    dialog
      .locator('[data-scroll-area="viewport"]')
      .evaluateAll((nodes) => nodes.map((node) => node.scrollTop));
  const drawerTop = await drawerScroll();
  const editor = card.locator(".monaco-editor");
  await editor.hover();
  await page.mouse.wheel(0, 80);
  // This fixture's result fits: wheel input still belongs to the editor.
  expect(await drawerScroll()).toEqual(drawerTop);
  expect(await pane.evaluate((el) => el.scrollTop)).toBe(top);
  await page.setViewportSize({ width: 390, height: 480 });
  await expect
    .poll(async () => {
      const box = (await card.boundingBox())!;
      return Math.max(
        0,
        -box.x,
        box.x + box.width - 390,
        box.y + box.height - 480,
      );
    })
    .toBeLessThan(1);
  await tool.click();
  await expect(card).toBeEmpty();
  await expect(dialog).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
});
