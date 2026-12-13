import { expect, test } from "@playwright/test";

test("agent logos stay centered in the two-line session rows", async ({
  page,
}) => {
  await page.goto("/iframe.html?id=sessions-panel--default&viewMode=story");
  const rows = page.locator(".tree-session");
  await expect(rows).toHaveCount(3);
  for (const row of await rows.all()) {
    const centers = await row.evaluate((node) => {
      const center = (element: Element) => {
        const box = element.getBoundingClientRect();
        return box.top + box.height / 2;
      };
      return {
        row: center(node),
        logo: center(node.querySelector(".agent-brand")!),
        label: center(node.querySelector(".session-label")!),
        indicator: center(node.querySelector(".session-indicator")!),
      };
    });
    expect(centers.logo).toBeCloseTo(centers.row, 3);
    expect(centers.logo).toBeCloseTo(centers.label, 3);
    expect(centers.logo).toBeCloseTo(centers.indicator, 3);
  }
});

test("project heading is muted and hover highlights the whole project", async ({
  page,
}) => {
  await page.goto("/iframe.html?id=sessions-panel--default&viewMode=story");
  const group = page.locator(".session-tree-group").first();
  const heading = group.locator(".tree-project");
  await expect(heading).toBeVisible();
  const tokens = await heading.evaluate((element) => {
    const probe = document.createElement("span");
    probe.style.color = "var(--ui-muted)";
    probe.style.fontFamily = "var(--ui-font-mono)";
    element.append(probe);
    const style = getComputedStyle(probe);
    const tokens = {
      muted: style.color,
      mono: style.fontFamily,
    };
    probe.remove();
    return tokens;
  });
  await expect(heading).toHaveCSS("font-weight", "400");
  await expect(heading).toHaveCSS("font-size", "11px");
  await expect(heading).toHaveCSS("font-family", tokens.mono);
  await expect(heading).toHaveCSS("color", tokens.muted);
  await page.mouse.move(0, 0);
  await expect(group).toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
  await heading.hover();
  await expect(heading).toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
  await expect(group).toHaveCSS("background-color", "rgb(32, 32, 32)");
  await group.locator(".tree-session").last().hover();
  await expect(group).toHaveCSS("background-color", "rgb(32, 32, 32)");
  await expect(group.locator(".tree-session").last()).toHaveCSS(
    "background-color",
    "rgb(40, 40, 40)",
  );
});

for (const [story, rows] of [
  ["default", 3],
  ["long-list", 24],
  ["working-phases", 8],
  ["collapsed", 1],
  ["empty", 0],
  ["loading", 0],
  ["unread-completed", 3],
  ["error-before-completion", 4],
  ["background-only", 3],
  ["background-with-unread", 3],
  ["lifecycle-states", 5],
  ["unread-beyond-scroll", 24],
] as const) {
  test(`session panel story ${story} renders`, async ({ page }) => {
    const errors: string[] = [];
    page.on("pageerror", (error) => errors.push(error.message));
    await page.goto(`/iframe.html?id=sessions-panel--${story}&viewMode=story`);
    await expect(page.locator(".tree-project")).toBeVisible();
    await expect(page.locator(".tree-session")).toHaveCount(rows);
    const current = page.locator('.tree-session[aria-current="true"]');
    if (rows) await expect(current).toBeVisible();
    if (story === "collapsed") {
      await page.locator(".tree-project").click();
      await expect(page.locator(".tree-session")).toHaveCount(3);
    } else if (rows) {
      await page.locator(".tree-project").click();
      await expect(page.locator(".tree-session")).toHaveCount(1);
      await expect(current).toBeVisible();
      await page.locator(".tree-project").click();
      await expect(page.locator(".tree-session")).toHaveCount(rows);
    }
    expect(errors).toEqual([]);
  });
}
