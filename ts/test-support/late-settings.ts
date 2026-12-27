import { expect, type Page } from "@playwright/test";

/** Holds back what fills the topics of Settings until it is let go. */
export async function holdSettings(page: Page) {
  let release = () => {};
  const released = new Promise<void>((resolve) => (release = resolve));
  await page.route(
    /\/cxz\.(Installation|Skill|Mcp|Account)\w*\/|\/host\//,
    async (route) => {
      await released;
      await route.continue();
    },
  );
  return release;
}

/** Goes to Connections while Installation above it has yet to fill in. */
async function toConnections(page: Page) {
  // Installation asks for nothing until it was in view.
  const installation = page.locator('[data-settings-topic="installation"]');
  await expect(
    installation.getByRole("region", { name: "Version" }),
  ).toHaveAttribute("aria-busy", "true");
  await installation.evaluate((el) =>
    el.nextElementSibling!.scrollIntoView({ block: "start" }),
  );
  return installation;
}

/**
 * Opens the menu of a row in Connections while the topics above have yet to
 * fill in, and expects the menu where it was once they have.
 */
export async function expectMenuToStay(
  page: Page,
  release: () => void,
  row: string,
  item: string,
) {
  const installation = await toConnections(page);
  const trigger = page.getByRole("button", { name: `Controls for ${row}` });
  await trigger.first().click();
  const menuitem = page.getByRole("menuitem", { name: item });
  await expect(menuitem).toBeInViewport({ ratio: 1 });
  const height = () => installation.evaluate((el) => el.clientHeight);
  const before = await height();
  const at = (await trigger.first().boundingBox())!;

  release();
  await expect
    .poll(async () => (await height()) - before)
    .toBeGreaterThan(page.viewportSize()!.height / 2);
  await expect(installation.locator('[aria-busy="true"]')).toHaveCount(0);
  await expect(installation).not.toContainText("Loading…");
  const now = (await trigger.first().boundingBox())!;
  expect(Math.abs(now.y - at.y)).toBeLessThan(2);
  await expect(menuitem).toBeInViewport({ ratio: 1 });
  await menuitem.click();
}

/**
 * Presses the menu's button of a row, lets the topics above fill in and only
 * then lets the button go. It has to be under the pointer all the time: also
 * before the next frame, when what was added is not even painted.
 */
export async function expectPressToHold(
  page: Page,
  release: () => void,
  row: string,
  item: string,
) {
  const installation = await toConnections(page);
  const trigger = page
    .getByRole("button", { name: `Controls for ${row}` })
    .first();
  await trigger.hover();
  await page.mouse.down();
  const moved = await trigger.evaluateHandle((el) => {
    const top = () => el.getBoundingClientRect().top;
    const at = top();
    const moved = { most: 0 };
    // Told after the page's own, and before anything else happens to the page.
    new MutationObserver(() => {
      moved.most = Math.max(moved.most, Math.abs(top() - at));
    }).observe(document.body, { childList: true, subtree: true });
    return moved;
  });
  release();
  await expect(
    installation.getByRole("region", { name: "Files for agents" }),
  ).toBeVisible();
  await expect(installation).not.toContainText("Loading…");
  await page.mouse.up();
  await expect(page.getByRole("menuitem", { name: item })).toBeVisible();
  expect((await moved.jsonValue()).most).toBeLessThan(2);
}
