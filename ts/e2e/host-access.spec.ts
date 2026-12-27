import { expect, test, type Page } from "@playwright/test";

async function open(page: Page, baseURL: string) {
  await page.request.post("/auth/login", {
    headers: { Origin: new URL(baseURL).origin },
    data: { token: "a".repeat(32) },
  });
  await page.goto("/setting/installation");
  return page.getByRole("region", {
    name: "Changes from the web",
    exact: true,
  });
}

test("a gateway that allows host changes says so, and asks for a session and an origin", async ({
  baseURL,
  page,
  playwright,
}) => {
  const section = await open(page, baseURL!);
  await expect(section).toContainText("Allowed");
  await expect(section).toContainText("Running");
  await expect(section.getByRole("list")).toHaveCount(0);

  const stranger = await playwright.request.newContext({
    baseURL,
    ignoreHTTPSErrors: true,
  });
  expect((await stranger.get("/host/")).status()).toBe(401);
  await stranger.dispose();
  const evil = await page.request.put("/host/anything", {
    headers: { Origin: "https://evil.example" },
    data: {},
  });
  expect(evil.status()).toBe(403);
});

test("a stopped helper and a missing host route have distinct recovery actions", async ({
  baseURL,
  page,
}) => {
  let answer: object | undefined = {
    changes: false,
    host: "unavailable",
    topics: [],
  };
  await page.route("**/host/", (route) =>
    answer
      ? route.fulfill({ json: answer })
      : route.fulfill({
          status: 404,
          contentType: "text/plain",
          body: "404 page not found",
        }),
  );
  const section = await open(page, baseURL!);
  await expect(section).toContainText("Off");
  await expect(section).toContainText('"host_changes": true');
  await expect(section.locator("code")).toHaveText([
    "cxz web up",
    "cxz web config-editor",
  ]);
  answer = undefined;
  await section.getByRole("button", { name: "Check again" }).click();
  await expect(section).toContainText(
    "This gateway does not provide host settings.",
  );
  answer = { changes: true, host: "ready", topics: [] };
  await section.getByRole("button", { name: "Check again" }).click();
  await expect(section).toContainText("Running");
  await expect(section).not.toContainText(
    "This gateway does not provide host settings.",
  );
  await expect(
    page.getByText("This host does not provide this setting.").first(),
  ).toBeVisible();
});
