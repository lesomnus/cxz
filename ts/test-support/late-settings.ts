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
 * Takes away the room that is left for what is loading, so that all of it moves
 * what is below: what is there may be of any height.
 */
const reserveNothing = (page: Page) =>
  page.addStyleTag({
    content: "[data-reserved] { min-height: 0 !important; }",
  });

/** Goes to Connections while Installation above it has yet to fill in. */
async function toConnections(page: Page) {
  await reserveNothing(page);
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

/** How somebody gets from Installation to a row in Connections. */
export type Way = "wheel" | "keyboard" | "scrollbar" | "link";

const viewportOf = (page: Page) =>
  page.locator("#settings-form .panel-scroll-content").first();

/** Waits until the viewport is where it was a moment ago. */
async function atRest(page: Page) {
  await viewportOf(page).evaluate(async (viewport) => {
    for (let still = 0, at = NaN; still < 10; ) {
      await new Promise(requestAnimationFrame);
      still = viewport.scrollTop === at ? still + 1 : 0;
      at = viewport.scrollTop;
    }
  });
}

/**
 * Goes to a row in Connections while the topics above have yet to fill in, lets
 * them, and expects the row where it was, without a press that says it matters.
 */
export async function expectRowToStay(
  page: Page,
  release: () => void,
  row: string,
  item: string,
  way: Way,
) {
  const { width, height } = page.viewportSize()!;
  await page.goto(
    way === "link" ? "/setting/connection" : "/setting/installation",
  );
  await reserveNothing(page);
  const installation = page.locator('[data-settings-topic="installation"]');
  const connections = page.locator('[data-settings-topic="connections"]');
  const trigger = page
    .getByRole("button", { name: `Controls for ${row}` })
    .first();
  await expect(trigger).toBeAttached();
  await expect(connections).not.toContainText("Loading…");
  await atRest(page);
  const inView = async () => {
    const box = (await trigger.boundingBox())!;
    return box.y > 0 && box.y + box.height < height;
  };
  if (way === "wheel") await page.mouse.move(width / 2, height / 2);
  // As somebody does who reads there: it is not what they go to.
  if (way === "keyboard")
    await installation.getByRole("heading", { name: "Version" }).click();
  // Neither the thumb nor what it moves tells the viewport of a gesture.
  if (way === "scrollbar")
    await trigger.evaluate((el) => el.scrollIntoView({ block: "center" }));
  if (way === "wheel" || way === "keyboard")
    for (let i = 0; i < 40 && !(await inView()); i++) {
      if (way === "wheel") await page.mouse.wheel(0, 100);
      else for (let i = 0; i < 4; i++) await page.keyboard.press("ArrowDown");
      await atRest(page);
    }
  await atRest(page);
  expect(await inView()).toBe(true);
  if (way !== "link")
    await expect(
      installation.getByRole("region", { name: "Version" }),
    ).toHaveAttribute("aria-busy", "true");
  const at = (await trigger.boundingBox())!;
  const tall = () => installation.evaluate((el) => el.clientHeight);
  const before = await tall();

  release();
  // Installation asks for the rest once it is in view, which it need not be.
  if (way !== "link") {
    await expect
      .poll(async () => (await tall()) - before)
      .toBeGreaterThan(height / 2);
    await expect(installation.locator('[aria-busy="true"]')).toHaveCount(0);
  }
  await expect(page.locator("#settings-form")).not.toContainText("Loading…");
  await atRest(page);
  const now = (await trigger.boundingBox())!;
  expect(Math.abs(now.y - at.y)).toBeLessThan(2);
  // Pressed where it was, without looking for it again.
  await page.mouse.click(at.x + at.width / 2, at.y + at.height / 2);
  await expect(page.getByRole("menuitem", { name: item })).toBeInViewport({
    ratio: 1,
  });
}

/** Waits for all of Settings, Installation being in view. */
async function toBeLoaded(page: Page) {
  const installation = page.locator('[data-settings-topic="installation"]');
  await expect(installation).toContainText("cxz self-update apply --server");
  await expect(installation.locator('[aria-busy="true"]')).toHaveCount(0);
  await expect(page.locator("#settings-form")).not.toContainText(/Loading/);
}

/**
 * Presses End, has a topic grow that the viewport went past on its way, and
 * expects it at the end that is there then.
 */
export async function expectToReachTheEnd(page: Page) {
  await page.goto("/setting/installation");
  await toBeLoaded(page);
  const viewport = viewportOf(page);
  await viewport.evaluate((el) => (el.scrollTop = 0));
  await atRest(page);
  await page.getByRole("heading", { name: "Appearance" }).click();
  await viewport.evaluate((el) => {
    const general = el.querySelector('[data-settings-topic="general"]')!;
    const half = (el.scrollHeight - el.clientHeight) / 2;
    el.addEventListener("scroll", function grow() {
      if (el.scrollTop < half) return;
      el.removeEventListener("scroll", grow);
      const extra = document.createElement("div");
      extra.style.height = "500px";
      general.append(extra);
      el.dataset.grownAt = String(el.scrollHeight - el.clientHeight);
    });
  });
  await page.keyboard.press("End");
  await expect(viewport).toHaveAttribute("data-grown-at", /./);
  await expect
    .poll(() =>
      viewport.evaluate((el) =>
        Math.abs(el.scrollHeight - el.clientHeight - el.scrollTop),
      ),
    )
    .toBeLessThan(2);
}

/**
 * Reads all of Settings, reloads it with the replies held back and expects
 * Connections to be about as far down as it will be.
 */
export async function expectRoomForTopics(page: Page) {
  const installation = page.locator('[data-settings-topic="installation"]');
  const down = () =>
    page
      .locator('[data-settings-topic="connections"]')
      .evaluate((el) => (el as HTMLElement).offsetTop);
  await page.goto("/setting/installation");
  await toBeLoaded(page);
  const release = await holdSettings(page);
  await page.reload();
  await expect(
    installation.getByRole("region", { name: "Version" }),
  ).toHaveAttribute("aria-busy", "true");
  const before = await down();
  release();
  await toBeLoaded(page);
  expect(Math.abs((await down()) - before)).toBeLessThan(40);
}
