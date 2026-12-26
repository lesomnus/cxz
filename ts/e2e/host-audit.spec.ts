import { expect, test } from "@playwright/test";

test("a change of the host is on record, with who asked for it", async ({
  baseURL,
  page,
}) => {
  const topics = ["audit"];
  await page.route("**/host/", (route) =>
    route.fulfill({ json: { changes: true, host: "ready", topics } }),
  );
  const entry = {
    time: "2026-01-02T03:04:05Z",
    at: "this installation",
    who: "its owner",
    from: "192.0.2.1:1234",
    method: "PUT",
    path: "/host/share/file",
  };
  await page.route("**/host/audit", (route) =>
    route.fulfill({
      json: {
        entries: [
          { ...entry, status: 200, what: "share/CLAUDE.md saved" },
          { ...entry, status: 403 },
        ],
      },
    }),
  );
  await page.request.post("/auth/login", {
    headers: { Origin: new URL(baseURL!).origin },
    data: { token: "a".repeat(32) },
  });
  await page.goto("/setting/installation");
  const section = page.getByRole("region", {
    name: "Record of changes",
    exact: true,
  });
  // The last one first.
  const items = section
    .getByRole("list", { name: "Record of changes" })
    .getByRole("listitem");
  await expect(items).toHaveCount(2);
  await expect(items.first()).toContainText("PUT /host/share/file");
  await expect(items.first()).toContainText("Refused (403)");
  await expect(items.last()).toContainText("share/CLAUDE.md saved");
  await expect(items.last()).toContainText("its owner · 192.0.2.1:1234");
  await expect(section).toContainText("cxz web audit");

  // An older helper has none, which the other sections say.
  topics[0] = "share";
  await page.reload();
  await expect(
    page.getByRole("region", { name: "Changes from the web", exact: true }),
  ).toContainText("Running");
  await expect(section).toHaveCount(0);
});
