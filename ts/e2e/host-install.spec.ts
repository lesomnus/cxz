import { expect, test } from "@playwright/test";

test("what another workspace root would leave outside is shown, with the command for the host", async ({
  baseURL,
  page,
}) => {
  await page.route("**/host/", (route) =>
    route.fulfill({
      json: { changes: true, host: "ready", topics: ["install"] },
    }),
  );
  await page.route("**/host/install", (route) => {
    expect(route.request().method()).toBe("GET");
    return route.fulfill({
      json: {
        workspace_root: "/home/me",
        image: "cxz:1",
        container: "cxz-0123",
        state: "running",
        projects: [
          { name: "web", workspace: "/home/me/code/web", running: true },
          { name: "old", workspace: "/home/me/code2/old", running: false },
        ],
      },
    });
  });
  await page.request.post("/auth/login", {
    headers: { Origin: new URL(baseURL!).origin },
    data: { token: "a".repeat(32) },
  });
  await page.goto("/setting/installation");
  const section = page.getByRole("region", {
    name: "Manager installation",
    exact: true,
  });
  await expect(section).toContainText("/home/me");
  await expect(section).toContainText("cxz:1");
  const root = section.getByLabel("Preview another workspace root").last();
  await root.fill("code");
  await expect(section).toContainText("Enter an absolute path");
  await root.fill("/home/me/code");
  const outside = section.getByRole("list", {
    name: "Projects outside the new root",
  });
  await expect(outside.getByRole("listitem")).toHaveCount(1);
  await expect(outside).toContainText("/home/me/code2/old");
  await expect(section.locator("code").last()).toHaveText(
    "cxz install --recreate --workspace-root /home/me/code --image cxz:1",
  );
  await root.fill("/home");
  await expect(section).toContainText("Every project of this installation");
  await root.fill("/home/me/");
  await expect(section).toContainText("This is the root it has.");
  // It is copied, not run: nothing here changes the installation.
  await expect(
    section.getByRole("button").filter({ hasNotText: "Copy" }),
  ).toHaveCount(0);
});
