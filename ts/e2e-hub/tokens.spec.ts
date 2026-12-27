import { expect, test } from "@playwright/test";
import { reset, signIn } from "./hub.ts";

test.beforeEach(({ request }) => reset(request));

test("a local token-only installation has no roster keys", async ({ page }) => {
  const listing = page.waitForResponse("**/hub/tokens");
  await signIn(page);
  expect((await listing).status()).toBe(404);
  await expect(page.getByRole("region", { name: "Access tokens" })).toHaveCount(
    0,
  );
  await expect(page.getByRole("button", { name: "New token" })).toHaveCount(0);
});

test("an app key requires approval, is shown once, and can be revoked", async ({
  page,
}) => {
  const node = "00000000-0000-4000-8000-000000000001";
  const key = {
    id: "key",
    name: "laptop",
    scope: `node:${node}`,
    allow: ["/cxz.Hub/Nodes"],
    date_created: "2026-01-01T00:00:00Z",
  };
  const secret = "rt_example";
  const account = "https://account.example/device";
  let shown = false;
  let approved = false;
  let polls = 0;
  let request: unknown;
  await page.route("**/hub/nodes", (route) =>
    route.fulfill({
      json: {
        nodes: [
          {
            id: node,
            name: "lab",
            state: "pending",
            date_created: key.date_created,
          },
        ],
      },
    }),
  );
  await page.route("**/hub/tokens", (route) =>
    route.fulfill({ json: { tokens: shown ? [key] : [] } }),
  );
  await page.route("**/hub/tokens/begin", (route) => {
    request = route.request().postDataJSON();
    return route.fulfill({
      json: {
        handle: "server-handle",
        user_code: "0123-4567",
        verification_uri: account,
        verification_uri_complete: account + "?user_code=0123-4567",
        interval: 1,
        expires_in: 90,
      },
    });
  });
  await page.route("**/hub/tokens/poll", (route) => {
    expect(route.request().postDataJSON()).toEqual({ handle: "server-handle" });
    polls++;
    if (!approved)
      return route.fulfill({
        status: 400,
        json: { error: "authorization_pending" },
      });
    shown = true;
    return route.fulfill({ json: { token: secret } });
  });
  await page.route("**/hub/tokens/key", (route) => {
    expect(route.request().method()).toBe("DELETE");
    shown = false;
    return route.fulfill({ status: 204 });
  });

  await signIn(page);
  const section = page.getByRole("region", { name: "Access tokens" });
  await expect(section).toContainText("No access tokens yet.");
  await section.getByRole("button", { name: "New token" }).click();
  const dialog = page.getByRole("dialog");
  const send = dialog.getByRole("button", { name: "Request approval" });
  await send.click();
  await expect(dialog.getByRole("alert")).toContainText(
    "Give the token a name",
  );
  await dialog.getByLabel("Name").fill(key.name);
  await expect(dialog.getByLabel("Days until it expires")).toHaveValue("90");
  await dialog.getByLabel("Days until it expires").fill("");
  await dialog
    .getByLabel("Node", { exact: true })
    .selectOption({ label: "lab" });
  const methods = dialog.getByLabel("Allowed methods, one per line");
  await expect(methods).toHaveValue(/\/cxz\.SessionService\/\*/);
  await methods.fill(key.allow.join("\n"));
  await send.click();
  await expect(dialog).toContainText("0123-4567");
  await expect(dialog.getByRole("link")).toHaveAttribute(
    "href",
    account + "?user_code=0123-4567",
  );
  await expect.poll(() => polls).toBeGreaterThan(0);
  expect(request).toEqual({
    name: key.name,
    scope: key.scope,
    allow: key.allow,
  });
  await expect(dialog).not.toContainText("server-handle");
  await expect(dialog).not.toContainText(secret);
  approved = true;
  await expect(dialog).toContainText(secret);
  await expect(dialog).toContainText(
    "cxz hub login --token-file - http://127.0.0.1:18083",
  );
  await page.keyboard.press("Escape");
  await expect(dialog).toContainText(secret);
  await dialog.getByRole("button", { name: "Close" }).click();
  await expect(dialog).toHaveCount(0);

  await page.reload();
  const row = section.getByRole("row", { name: /laptop/ });
  await expect(row).toContainText(key.scope);
  await expect(row).toContainText("Never");
  await row.getByText("Allowed methods").click();
  await expect(row).toContainText(key.allow[0]);
  await expect(page.locator("body")).not.toContainText(secret);
  await row.getByRole("button", { name: "Controls for laptop" }).click();
  await page.getByRole("menuitem", { name: "Revoke" }).click();
  await dialog.getByRole("button", { name: "Revoke", exact: true }).click();
  await expect(section).toContainText("No access tokens yet.");
});
