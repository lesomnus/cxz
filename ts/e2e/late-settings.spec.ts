import { expect, test, type Page } from "@playwright/test";
import {
  expectMenuToStay,
  expectPressToHold,
  expectRoomForTopics,
  expectRowToStay,
  expectToReachTheEnd,
  holdSettings,
} from "../test-support/late-settings.ts";

const signIn = async (page: Page, baseURL?: string) =>
  expect(
    (
      await page.request.post("/auth/login", {
        headers: { Origin: new URL(baseURL!).origin },
        data: { token: "a".repeat(32) },
      })
    ).ok(),
  ).toBe(true);

// The gateway of all these files holds a bounded number of sessions for a user.
test.afterEach(async ({ baseURL, page }) => {
  const left = await page.request.post("/auth/logout", {
    headers: { Origin: new URL(baseURL!).origin },
  });
  expect(left.ok()).toBe(true);
});

for (const viewport of [
  { width: 1280, height: 720 },
  { width: 390, height: 664 },
])
  test(`a connection's menu stays while Settings fills in at ${viewport.width}px`, async ({
    baseURL,
    page,
  }) => {
    await page.setViewportSize(viewport);
    await signIn(page, baseURL);
    const release = await holdSettings(page);
    await page.goto("/setting/installation");
    await expectMenuToStay(page, release, "local", "Compose override");
    await expect(page.getByRole("dialog")).toBeVisible();
  });

test.describe("with a mouse", () => {
  test.use({ isMobile: false, hasTouch: false });
  for (const viewport of [
    { width: 1280, height: 720 },
    { width: 390, height: 664 },
  ])
    for (const way of ["wheel", "keyboard", "scrollbar", "link"] as const)
      test(`a connection reached by ${way} stays while Settings fills in at ${viewport.width}px`, async ({
        baseURL,
        page,
      }) => {
        await page.setViewportSize(viewport);
        await signIn(page, baseURL);
        const release = await holdSettings(page);
        await expectRowToStay(page, release, "local", "Compose override", way);
      });

  test("the end is reached though a topic grows on the way", async ({
    baseURL,
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await signIn(page, baseURL);
    await expectToReachTheEnd(page);
  });

  for (const width of [1280, 390])
    test(`Settings leaves room for what it is about to show at ${width}px`, async ({
      baseURL,
      page,
    }) => {
      await page.setViewportSize({ width, height: 720 });
      await signIn(page, baseURL);
      await expectRoomForTopics(page);
    });
});

test("a connection's menu opens when Settings fills in during the press", async ({
  baseURL,
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 720 });
  await signIn(page, baseURL);
  const release = await holdSettings(page);
  await page.goto("/setting/installation");
  await expectPressToHold(page, release, "local", "Compose override");
});

test("a connection's menu stays when a topic above gets shorter", async ({
  baseURL,
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 720 });
  await signIn(page, baseURL);
  await page.goto("/setting/connection");
  const extra = await page
    .locator('[data-settings-topic="general"]')
    .evaluateHandle((topic) => {
      const extra = document.createElement("div");
      extra.style.height = "200px";
      topic.append(extra);
      return extra;
    });
  const trigger = page.getByRole("button", { name: "Controls for local" });
  await expect(trigger).toBeEnabled();
  // At the end the browser moves the viewport itself, which is enough.
  await trigger.evaluate((el) => {
    const viewport = el.closest('[data-scroll-area="viewport"]')!;
    viewport.scrollTop = viewport.scrollHeight;
  });
  await trigger.click();
  const at = (await trigger.boundingBox())!;
  await extra.evaluate(async (el) => {
    el.remove();
    for (let i = 0; i < 4; i++) await new Promise(requestAnimationFrame);
  });
  expect(Math.abs((await trigger.boundingBox())!.y - at.y)).toBeLessThan(2);
  await expect(
    page.getByRole("menuitem", { name: "Compose override" }),
  ).toBeInViewport({ ratio: 1 });
});
