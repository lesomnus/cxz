import { expect, test } from "@playwright/test";
import {
  expectMenuToStay,
  holdSettings,
} from "../test-support/late-settings.ts";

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
    await page.request.post("/auth/login", {
      headers: { Origin: new URL(baseURL!).origin },
      data: { token: "a".repeat(32) },
    });
    const release = await holdSettings(page);
    await page.goto("/setting/installation");
    await expectMenuToStay(page, release, "local", "Compose override");
    await expect(page.getByRole("dialog")).toBeVisible();
  });
