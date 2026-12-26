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
  // Installation asks for nothing until it was in view.
  const installation = page.locator('[data-settings-topic="installation"]');
  await expect(
    installation.getByRole("region", { name: "Version" }),
  ).toHaveAttribute("aria-busy", "true");
  await installation.evaluate((el) =>
    el.nextElementSibling!.scrollIntoView({ block: "start" }),
  );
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
