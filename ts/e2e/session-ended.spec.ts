import { devices, expect, test } from "@playwright/test";

test.use({
  ...devices["Desktop Chrome"],
  viewport: { width: 1440, height: 900 },
});

test("a session that ends under an open page leads to sign-in and back to the draft", async ({
  page,
  baseURL,
}) => {
  await page.goto("/");
  const signIn = async () => {
    await page.getByLabel("Web access token").fill("a".repeat(32));
    await page.getByRole("button", { name: "Connect", exact: true }).click();
  };
  await signIn();
  await page
    .getByRole("link", { name: /demo-chat/ })
    .first()
    .click();
  const composer = page.getByRole("textbox", { name: "Message", exact: true });
  await composer.fill("Not sent yet");
  const address = page.url();

  // The gateway forgets the session, as it does when it restarts.
  const ended = await page.request.post("/auth/logout", {
    headers: { Origin: baseURL! },
  });
  expect(ended.ok()).toBe(true);
  await expect(page.getByLabel("Web access token")).toBeVisible();
  await expect(page.getByRole("status")).toContainText(
    "Message drafts in this tab are kept.",
  );
  expect(page.url()).toBe(address);

  await signIn();
  await expect(composer).toHaveText("Not sent yet");
});
