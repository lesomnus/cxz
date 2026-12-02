import { test, expect } from "@playwright/test";
test("mobile sign-in, conversation, questions, drafts and sign-out", async ({
  page,
  context,
}) => {
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto("/");
  await page.getByLabel("Web access token").fill("a".repeat(32));
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  await expect(
    page.getByRole("main", { name: "Sessions", exact: true }),
  ).toBeVisible();
  await page
    .getByRole("link", { name: /demo-chat/ })
    .first()
    .click();
  await expect(page.getByRole("heading", { name: "Ready" })).toBeVisible();
  await expect(page.locator(".response-settings")).toHaveText(
    "fixture-model · high",
  );
  await expect(
    page.getByLabel("Response metrics", { exact: true }),
  ).toContainText("00:00:04");
  await expect(
    page.locator('.response-metric[data-metric="duration"]'),
  ).toHaveAttribute("aria-label", "Duration: 4.2s");
  const question = page.getByRole("region", { name: "Question", exact: true });
  await expect(
    question.getByRole("radio", { name: /Development/ }),
  ).toBeVisible();
  await question.getByRole("radio", { name: /Development/ }).check();
  await question.getByRole("button", { name: "Submit", exact: true }).click();
  await expect(question).toHaveCount(0);
  expect(await page.evaluate(() => "pwned" in window)).toBe(false);
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);
  await page
    .getByRole("textbox", { name: "Message", exact: true })
    .fill("초안 preserved");
  await page.goBack();
  await page
    .getByRole("link", { name: /demo-chat/ })
    .first()
    .click();
  await expect(
    page.getByRole("textbox", { name: "Message", exact: true }),
  ).toHaveValue("초안 preserved");
  await page.getByRole("button", { name: "Send", exact: true }).click();
  await expect(
    page.getByRole("textbox", { name: "Message", exact: true }),
  ).toHaveValue("");
  await expect(
    page.locator("article.input").filter({ hasText: "초안 preserved" }),
  ).toHaveCount(1);
  await context.setOffline(true);
  await expect(page.locator(".conversation")).toHaveAttribute(
    "aria-description",
    /Disconnected · retrying/,
  );
  await context.setOffline(false);
  await expect(
    page
      .locator(".response")
      .first()
      .getByRole("img", { name: "Claude", exact: true }),
  ).toBeVisible();
  await expect(page.locator(".conversation")).toHaveAttribute(
    "aria-description",
    /idle · Live/,
    {
      timeout: 15000,
    },
  );
  await expect(
    page.locator("article.input").filter({ hasText: "초안 preserved" }),
  ).toHaveCount(1);
  await page.reload();
  await expect(page).toHaveURL(/\/session\/demo-chat\?connection=%40local$/);
  await expect(
    page.getByRole("textbox", { name: "Message", exact: true }),
  ).toBeVisible();
  await expect(
    page.locator("article.input").filter({ hasText: "초안 preserved" }),
  ).toHaveCount(1);
  await expect(page.locator(".response-settings")).toHaveText(
    "fixture-model · high",
  );
  await page.screenshot({
    path: "test-results/mobile-conversation.png",
    fullPage: true,
  });
  await page.goBack();
  await page.getByRole("button", { name: "Profile", exact: true }).click();
  await page.getByRole("menuitem", { name: "Sign out", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "Connect", exact: true }),
  ).toBeVisible();
  expect(errors).toEqual([]);
});
