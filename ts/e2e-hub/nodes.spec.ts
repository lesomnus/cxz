import { expect, test } from "@playwright/test";

// The hub itself, with its real store and sessions. Only the machine is missing:
// what `cxz web join` sends is sent from here, and nothing attaches after it.
test("an administrator signs in with the token and manages a node on a real hub", async ({
  page,
  request,
}) => {
  await page.goto("/setting/connection");
  await page.getByLabel("Web access token").fill("a".repeat(32));
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  await expect(page).toHaveURL(/\/setting\/connection$/);

  // Somebody whose provider this hub does not have any more.
  const everyone = page.getByRole("table", { name: "Everyone's nodes" });
  const carols = everyone.getByRole("row", { name: /carols/ });
  await expect(carols).toContainText("carol@example.com");
  await expect(carols).toContainText("suspended");
  await everyone.getByRole("button", { name: "Controls for carols" }).click();
  await page.getByRole("menuitem", { name: "Remove" }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Remove", exact: true })
    .click();
  await expect(everyone).toHaveCount(0);

  const mine = page.getByRole("table", { name: "Your nodes" });
  await page.getByRole("button", { name: "Add node" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Name").fill("local");
  await dialog.getByRole("button", { name: "Add node" }).click();
  await expect(dialog.getByRole("alert")).toContainText("that name is taken");
  await dialog.getByLabel("Name").fill("box");
  await dialog.getByRole("button", { name: "Add node" }).click();
  const join = async () => {
    const command = await dialog.locator("code").first().textContent();
    const [, token, origin] =
      /^cxz web join --token ([0-9a-f]{64}) (\S+)$/.exec(command!)!;
    expect(origin).toBe("http://127.0.0.1:18083");
    const joined = await request.post("/attach/join", {
      headers: { Authorization: `Bearer ${token}` },
    });
    expect(joined.status()).toBe(200);
  };
  await expect(dialog).toContainText("cxz web up");
  await expect(mine.getByRole("row", { name: /box/ })).toContainText(
    "not joined yet",
  );
  await join();
  await expect(mine.getByRole("row", { name: /box/ })).toContainText(
    "not attached",
  );
  await expect(dialog.getByRole("status").last()).toContainText(
    "Waiting for box",
  );
  await dialog.getByRole("button", { name: "Close" }).click();

  // Joined, it is one of the connections without a reload, and waited for.
  await expect(
    page.locator(".connection-list tbody tr").filter({ hasText: "box" }),
  ).toContainText("not attached");
  await mine.getByRole("link", { name: "box" }).click();
  await expect(
    page.getByRole("heading", { name: "Waiting for this connection" }),
  ).toBeVisible();
  await page.getByRole("link", { name: "Manage nodes" }).click();

  await mine.getByRole("button", { name: "Controls for box" }).click();
  await page.getByRole("menuitem", { name: "New join token" }).click();
  await dialog.getByRole("button", { name: "Make token" }).click();
  await join();
  await dialog.getByRole("button", { name: "Close" }).click();

  await mine.getByRole("button", { name: "Controls for box" }).click();
  await page.getByRole("menuitem", { name: "Rename" }).click();
  await dialog.getByRole("textbox", { name: "Name" }).fill("local");
  await dialog.getByRole("button", { name: "Rename" }).click();
  await expect(dialog.getByRole("alert")).toContainText("that name is taken");
  await dialog.getByRole("textbox", { name: "Name" }).fill("laptop");
  await dialog.getByRole("button", { name: "Rename" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(mine.getByRole("link", { name: "laptop" })).toBeVisible();
  await expect(
    page.locator(".connection-list tbody tr").filter({ hasText: "laptop" }),
  ).toHaveCount(1);
  await expect(page.locator(".connection-list")).not.toContainText("box");

  await mine.getByRole("button", { name: "Controls for laptop" }).click();
  await page.getByRole("menuitem", { name: "Remove" }).click();
  await dialog.getByRole("button", { name: "Remove", exact: true }).click();
  await expect(mine).toHaveCount(0);
  await expect(page.locator(".connection-list")).not.toContainText("laptop");
});
