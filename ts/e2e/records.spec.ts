import { devices, expect, test } from "@playwright/test";

// A real policy file behind the fixture's Manager; see
// internal/webui/browser_records_test.go.
test.use({
  ...devices["Desktop Chrome"],
  viewport: { width: 1280, height: 1000 },
});

test("what sessions record is read, limited after a confirmation, and reported per project", async ({
  page,
  baseURL,
}) => {
  const auth = await page.request.post("/auth/login", {
    headers: { Origin: baseURL! },
    data: { token: "a".repeat(32) },
  });
  expect(auth.ok()).toBe(true);
  await page.goto("/setting/record");
  const topic = page.getByRole("region", {
    name: "Session records",
    exact: true,
  });
  const limit = (name: string) =>
    topic.getByRole("combobox", { name: `Limit of ${name}`, exact: true });
  const work = limit("Tool input and output");
  await expect(work).toContainText("32 MiB");
  await expect(limit("Conversation")).toContainText("64 MiB");
  await expect(limit("Provider replies, verbatim")).toContainText(
    "Not recorded",
  );

  // Nothing is saved until it is confirmed, with what it does to older sessions.
  const choose = async (value: string) => {
    await work.click();
    await page.getByRole("option", { name: value, exact: true }).click();
  };
  const dialog = page.getByRole("dialog", { name: "Change what is recorded?" });
  await choose("8 MiB");
  await expect(dialog).toContainText("Tool input and output: 8 MiB");
  await expect(dialog).toContainText("permanently removed from every session");
  await expect(dialog).toContainText(
    "Sessions from before cxz had these limits",
  );
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(work).toContainText("32 MiB");

  await choose("8 MiB");
  await dialog.getByRole("button", { name: "Change", exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(work).toContainText("8 MiB");
  await expect(topic).toContainText("Saved.");
  await expect(topic).toContainText("website: its runtime is older");
  await expect(topic).toContainText("tools: not applied. connection refused");
  await expect(topic).not.toContainText("demo:");

  // It is the server's, and older sessions are asked about once.
  await page.reload();
  await expect(work).toContainText("8 MiB");
  await choose("16 MiB");
  await expect(dialog).toContainText("Nothing that is recorded now is removed");
  await expect(dialog).not.toContainText("Sessions from before");
  await dialog.getByRole("button", { name: "Cancel" }).click();
});
