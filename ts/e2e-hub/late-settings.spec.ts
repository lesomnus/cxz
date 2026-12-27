import { expect, test } from "@playwright/test";
import {
  expectMenuToStay,
  expectPressToHold,
  expectRowToStay,
  holdSettings,
} from "../test-support/late-settings.ts";
import { reset, signIn } from "./hub.ts";

test.beforeEach(({ request }) => reset(request));

for (const viewport of [
  { width: 1280, height: 720 },
  { width: 390, height: 664 },
])
  test(`a node's menu stays while Settings fills in at ${viewport.width}px`, async ({
    page,
  }) => {
    await page.setViewportSize(viewport);
    await signIn(page);
    await page.evaluate(() =>
      fetch("/hub/nodes", {
        method: "POST",
        body: JSON.stringify({ name: "box" }),
      }),
    );
    const release = await holdSettings(page);
    await page.goto("/setting/installation");
    await expectMenuToStay(page, release, "box", "New join token");
    await expect(page.getByRole("dialog")).toBeVisible();
  });

for (const viewport of [
  { width: 1280, height: 720 },
  { width: 390, height: 664 },
])
  for (const way of ["wheel", "keyboard", "scrollbar", "link"] as const)
    test(`a node reached by ${way} stays while Settings fills in at ${viewport.width}px`, async ({
      page,
    }) => {
      await page.setViewportSize(viewport);
      await signIn(page);
      await page.evaluate(() =>
        fetch("/hub/nodes", {
          method: "POST",
          body: JSON.stringify({ name: "box" }),
        }),
      );
      const release = await holdSettings(page);
      await expectRowToStay(page, release, "box", "New join token", way);
    });

test("a node's menu opens when Settings fills in during the press", async ({
  page,
}) => {
  await signIn(page);
  await page.evaluate(() =>
    fetch("/hub/nodes", {
      method: "POST",
      body: JSON.stringify({ name: "box" }),
    }),
  );
  const release = await holdSettings(page);
  await page.goto("/setting/installation");
  await expectPressToHold(page, release, "box", "New join token");
});

// The list of connections is in the same topic, above the nodes.
test("a node's menu stays while another node becomes a connection", async ({
  page,
  request,
}) => {
  await signIn(page);
  const add = (name: string) =>
    page.evaluate(
      async (name) =>
        (
          await fetch("/hub/nodes", {
            method: "POST",
            body: JSON.stringify({ name }),
          })
        ).json(),
      name,
    );
  await add("a-box");
  const other = await add("z-box");
  await page.reload();
  const trigger = page
    .getByRole("table", { name: "Your nodes" })
    .getByRole("button", { name: "Controls for a-box" });
  await trigger.click();
  const item = page.getByRole("menuitem", { name: "New join token" });
  await expect(item).toBeInViewport({ ratio: 1 });
  const at = (await trigger.boundingBox())!;

  const joined = await request.post("/attach/join", {
    headers: { Authorization: `Bearer ${other.join_token}` },
  });
  expect(joined.status()).toBe(200);
  await expect(
    page.locator(".connection-list tbody tr").filter({ hasText: "z-box" }),
  ).toHaveCount(1, { timeout: 15_000 });
  expect(Math.abs((await trigger.boundingBox())!.y - at.y)).toBeLessThan(2);
  await expect(item).toBeInViewport({ ratio: 1 });
});
