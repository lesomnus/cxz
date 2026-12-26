import { devices, expect, test } from "@playwright/test";

test.use({
  ...devices["Desktop Chrome"],
  viewport: { width: 1280, height: 900 },
});

test("installation files are shown for the active host and changed only on it", async ({
  page,
  baseURL,
}) => {
  expect((await page.request.get("/configuration/compose")).status()).toBe(401);
  const auth = await page.request.post("/auth/login", {
    headers: { Origin: baseURL! },
    data: { token: "a".repeat(32) },
  });
  expect(auth.ok()).toBe(true);
  await page.addInitScript(() =>
    localStorage.setItem(
      "cxz.connections",
      JSON.stringify([
        { name: "Other installation", target: "https://cxz.example" },
      ]),
    ),
  );
  // A host that takes changes has another editor: host-devcontainer.spec.ts.
  await page.route("**/host/", (route) =>
    route.fulfill({ json: { changes: false, host: "ready", topics: [] } }),
  );
  await page.goto("/setting/connection");
  const table = page.getByRole("table", { name: "Connections" });
  const row = table.getByRole("row").filter({
    has: page.getByRole("cell", { name: baseURL!, exact: true }),
  });
  const more = row.getByRole("cell").last().getByRole("button");
  await expect(
    table.getByRole("button", { name: "Controls for Other installation" }),
  ).toBeDisabled();
  await expect(more).toBeEnabled();
  const button = (await more.boundingBox())!;
  expect(button.height).toBeCloseTo(button.width, 1);
  async function show(name: string) {
    await more.click();
    await page.getByRole("menuitem", { name, exact: true }).click();
    return page.getByRole("dialog", { name, exact: true });
  }
  const writes: string[] = [];
  page.on("request", (request) => {
    if (request.url().includes("/configuration/") && request.method() !== "GET")
      writes.push(request.url());
  });
  for (const [name, kind, file, command] of [
    [
      "Compose override",
      "compose",
      "docker-compose.yaml",
      "cxz edit docker-compose",
    ],
    [
      "Default devcontainer template",
      "template",
      "devcontainer.json",
      "beside settings.jsonc",
    ],
  ] as const) {
    const dialog = await show(name);
    await expect(dialog.locator(".monaco-editor .view-lines")).toBeVisible();
    await expect(dialog).toContainText(command);
    const lines = dialog.locator(".view-lines");
    await expect(lines).not.toHaveText("");
    const text = await lines.innerText();
    await dialog.getByRole("textbox", { name: file, exact: true }).press("x");
    expect(await lines.innerText()).toBe(text);
    await expect(dialog.getByRole("button", { name: "Add file" })).toHaveCount(
      0,
    );
    const close = dialog.getByRole("button", { name: "Close", exact: true });
    await close.click();
    await expect(dialog).toHaveCount(0);

    // The page has no way to, and the gateway takes none.
    const path = `/configuration/${kind}`;
    const before = await (await page.request.get(path)).json();
    const refused = await page.request.put(path, {
      headers: { Origin: new URL(baseURL!).origin },
      data: { ...before, builtin: undefined },
    });
    expect(refused.status()).toBe(403);
    expect((await refused.json()).message).toContain("installation's host");
    expect(await (await page.request.get(path)).json()).toEqual(before);
  }
  expect(writes).toEqual([]);
});
