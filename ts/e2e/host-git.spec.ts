import { expect, test, type Page } from "@playwright/test";

const state = {
  git: { files: 2 },
  github: { hosts: [{ host: "github.com", user: "me", protocol: "ssh" }] },
  projects: [
    { id: "1", name: "web", running: true },
    { id: "2", name: "api", running: true },
    { id: "3", name: "old", running: false },
  ],
};

async function open(page: Page, baseURL: string, changes: boolean) {
  await page.route("**/host/", (route) =>
    route.fulfill({ json: { changes, host: "ready", topics: ["git"] } }),
  );
  await page.request.post("/auth/login", {
    headers: { Origin: new URL(baseURL).origin },
    data: { token: "a".repeat(32) },
  });
  await page.goto("/setting/installation");
  return page.getByRole("region", { name: "Git and GitHub", exact: true });
}

test("the Git configuration is copied, with what came of each project", async ({
  baseURL,
  page,
}) => {
  let failed: Record<string, string> = { "2": "it is full" };
  await page.route("**/host/git", (route) => route.fulfill({ json: state }));
  await page.route("**/host/git/sync", (route) => {
    expect(route.request().method()).toBe("POST");
    return route.fulfill({
      json: { failed, synced: 2 - Object.keys(failed).length, later: 1 },
    });
  });
  const section = await open(page, baseURL!, true);
  const projects = section.getByRole("list", { name: "Projects" });
  const copy = section.getByRole("button", { name: "Copy Git configuration" });
  await copy.click();
  await expect(section).toContainText("1 failed, as shown");
  await expect(projects.getByRole("listitem", { name: "web" })).toContainText(
    "Copied",
  );
  await expect(projects.getByRole("listitem", { name: "api" })).toContainText(
    "it is full",
  );
  await expect(projects.getByRole("listitem", { name: "old" })).toContainText(
    "starts next",
  );
  failed = {};
  await copy.click();
  await expect(section).toContainText(
    "Copied to 2 running projects. 1 more gets it when it starts.",
  );
  await expect(projects).not.toContainText("it is full");
  // gh's login is shown and has no control.
  await expect(section).toContainText("me · ssh");
  await expect(section).toContainText("cxz github sync");
});

test("a configuration with credentials, or a closed gateway, leaves the copy to the host", async ({
  baseURL,
  page,
}) => {
  let current: object = {
    ...state,
    git: { files: 1, credentials: ["http.extraheader"] },
  };
  await page.route("**/host/git", (route) => route.fulfill({ json: current }));
  const section = await open(page, baseURL!, true);
  const copy = section.getByRole("button", { name: "Copy Git configuration" });
  await expect(section).toContainText("credentials in http.extraheader");
  await expect(copy).toHaveCount(0);
  await page.unroute("**/host/");
  current = state;
  await open(page, baseURL!, false);
  await expect(section).toContainText("from 2 files");
  await page.unroute("**/host/");
  current = { ...state, git: { files: 1 } };
  await open(page, baseURL!, false);
  await expect(section).toContainText("from 1 file.");
  await expect(copy).toHaveCount(0);
  await expect(
    section.locator("code", { hasText: "cxz gitconfig" }),
  ).toBeVisible();
});
