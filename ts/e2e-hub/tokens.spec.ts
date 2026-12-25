import { expect, test } from "@playwright/test";

// The token is made in the browser and used as a program uses it: a request of
// its own, with neither the page's cookie nor its Origin.
test("an access token is shown once, works without a browser and is revoked", async ({
  page,
  playwright,
}) => {
  const program = await playwright.request.newContext({
    baseURL: "http://127.0.0.1:18083",
  });
  const nodes = (token: string) =>
    program.get("/hub/nodes", {
      headers: { Authorization: `Bearer ${token}` },
    });

  await page.goto("/setting/connection");
  await page.getByLabel("Web access token").fill("a".repeat(32));
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  const section = page.getByRole("region", { name: "Access tokens" });
  await expect(section).toContainText("No access tokens yet.");

  await section.getByRole("button", { name: "New token" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Make token" }).click();
  await expect(dialog.getByRole("alert")).toContainText(
    "Give the token a name",
  );
  await dialog.getByLabel("Name").fill("laptop");
  await expect(dialog.getByLabel("Days until it expires")).toHaveValue("90");
  await dialog.getByLabel("Days until it expires").fill("366");
  await dialog.getByRole("button", { name: "Make token" }).click();
  await expect(dialog.getByRole("alert")).toContainText("1 to 365");
  await dialog.getByLabel("Days until it expires").fill("30");
  await dialog.getByRole("button", { name: "Make token" }).click();

  const token = (await dialog.locator("code").first().textContent())!;
  expect(token).toMatch(/^cxzp_[0-9a-f]{64}$/);
  await expect(dialog).toContainText("cxz hub login http://127.0.0.1:18083");
  // It is not told again, so nothing but Close loses it.
  await page.keyboard.press("Escape");
  await expect(dialog).toContainText(token);
  expect((await nodes(token)).status()).toBe(200);
  await dialog.getByRole("button", { name: "Close" }).click();
  await expect(dialog).toHaveCount(0);

  await page.reload();
  const row = section
    .getByRole("table", { name: "Access tokens" })
    .getByRole("row", { name: /laptop/ });
  await expect(row).toBeVisible();
  await expect(row).not.toContainText("—"); // it was used
  await expect(page.locator("body")).not.toContainText("cxzp_");

  await row.getByRole("button", { name: "Controls for laptop" }).click();
  await page.getByRole("menuitem", { name: "Revoke" }).click();
  await dialog.getByRole("button", { name: "Revoke", exact: true }).click();
  await expect(section).toContainText("No access tokens yet.");
  expect((await nodes(token)).status()).toBe(401);
  await program.dispose();
});
