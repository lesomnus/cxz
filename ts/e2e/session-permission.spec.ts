import { test, expect, type Page } from "@playwright/test";

async function openConversation(page: Page) {
  await page.request.post("/auth/login", {
    headers: { Origin: "https://127.0.0.1:18081" },
    data: { token: "a".repeat(32) },
  });
  await page.goto("/session/demo-chat");
  await expect(page.locator(".conversation")).toHaveAttribute(
    "aria-description",
    /Live/,
  );
}
async function openPermission(page: Page, current: string) {
  await page.getByRole("button", { name: "Session menu", exact: true }).click();
  await page
    .getByRole("menuitem", { name: `Permissions: ${current}`, exact: true })
    .click();
  const dialog = page.getByRole("dialog", {
    name: "Permission mode",
    exact: true,
  });
  await expect(dialog).toContainText(`Saved mode: ${current}`);
  await expect(dialog).toContainText(
    "Questions and unknown request types always need a person",
  );
  return dialog;
}
async function choose(page: Page, name: RegExp) {
  await page
    .getByRole("dialog", { name: "Permission mode", exact: true })
    .getByRole("combobox", { name: "Permission mode" })
    .click();
  await page.getByRole("option", { name }).click();
}

test("the permission mode changes for one session, and full control is confirmed", async ({
  page,
}) => {
  const requests: { mode: string; runId: string }[] = [];
  page.on("request", (request) => {
    if (request.url().endsWith("/cxz.SessionService/Permission"))
      requests.push(request.postDataJSON());
  });
  await openConversation(page);

  let dialog = await openPermission(page, "Full control");
  const change = dialog.getByRole("button", { name: "Change", exact: true });
  await expect(change).toBeDisabled();
  await choose(page, /^Ask/);
  await change.click();
  await expect(dialog).toBeHidden();

  dialog = await openPermission(page, "Ask");
  const allow = dialog.getByRole("button", {
    name: "Allow full control",
    exact: true,
  });
  await expect(allow).toHaveCount(0);
  await choose(page, /^Full control/);
  await expect(dialog).toContainText("approved without asking you");
  // Choosing it is not yet doing it.
  await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(dialog).toBeHidden();
  expect(requests.map(({ mode }) => mode)).toEqual(["ask"]);

  // The saved mode is the server's: a page that starts over reads it back.
  await page.reload();
  dialog = await openPermission(page, "Ask");
  await choose(page, /^Full control/);
  await allow.click();
  await expect(dialog).toBeHidden();
  dialog = await openPermission(page, "Full control");
  expect(requests).toMatchObject([
    { mode: "ask", runId: "run" },
    { mode: "full", runId: "run" },
  ]);
});

test("a failed permission change leaves the saved mode shown", async ({
  page,
}) => {
  await openConversation(page);
  await page.route("**/cxz.SessionService/Permission", (route) =>
    route.fulfill({
      status: 503,
      json: { code: "unavailable", message: "runtime unreachable" },
    }),
  );
  const dialog = await openPermission(page, "Full control");
  await choose(page, /^Ask/);
  await dialog.getByRole("button", { name: "Change", exact: true }).click();
  await expect(dialog).toContainText("Could not confirm the change.");
  await expect(dialog).toContainText("Saved mode: Full control");
  await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(dialog).toBeHidden();
  await openPermission(page, "Full control");
});

test("a stopped session says why its permission mode cannot change", async ({
  page,
}) => {
  await page.route("**/cxz.SessionService/Get", async (route) => {
    const response = await route.fetch();
    const session = await response.json();
    session.status.state = "stopped";
    await route.fulfill({ response, json: session });
  });
  await openConversation(page);
  const dialog = await openPermission(page, "Full control");
  await expect(
    dialog.getByRole("combobox", { name: "Permission mode" }),
  ).toBeDisabled();
  await expect(dialog.getByRole("status")).toContainText(
    "only be changed while the session is running",
  );
  await expect(
    dialog.getByRole("button", { name: "Change", exact: true }),
  ).toBeDisabled();
});

test("an interrupted turn is said in words", async ({ page }) => {
  const frame = (value: unknown, flags = 0) => {
    const body = Buffer.from(JSON.stringify(value));
    const head = Buffer.alloc(5);
    head[0] = flags;
    head.writeUInt32BE(body.length, 1);
    return Buffer.concat([head, body]);
  };
  const event = (seq: string, kind: string, text: string) => ({
    seq,
    kind,
    text,
    runId: "run",
    timeMs: "1710000000000",
  });
  const events = [
    event("1", "input", "Count to ten"),
    event("2", "turn_end", "interrupted"),
  ];
  await page.route("**/cxz.SessionService/Transcript", (route) =>
    route.fulfill({ json: { events, snapshotSeq: "2" } }),
  );
  await page.route("**/cxz.SessionService/Rows", (route) =>
    route.fulfill({
      contentType: "application/connect+json",
      body: Buffer.concat([frame({}, 2)]),
    }),
  );
  await openConversation(page);
  const transcript = page.locator(".conversation");
  await expect(transcript).toContainText("Turn interrupted");
  await expect(transcript).not.toContainText("turn_end");
});
