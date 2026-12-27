import { expect, type APIRequestContext, type Page } from "@playwright/test";

/** A hub as it was at first, whatever an earlier test left or failed to remove. */
export async function reset(request: APIRequestContext) {
  expect((await request.post("/fixture/reset")).status()).toBe(200);
}

export async function signIn(page: Page, topic = "connection") {
  await page.goto(`/setting/${topic}`);
  await page.getByLabel("Web access token").fill("a".repeat(32));
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  // The sign-in page already has the target URL. Wait for authenticated content.
  await expect(page.locator("#settings-form")).toBeVisible();
  await expect(page).toHaveURL(new RegExp(`/setting/${topic}$`));
}
