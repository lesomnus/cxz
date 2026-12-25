import { devices, expect, test } from "@playwright/test";

test.use({
  ...devices["Desktop Chrome"],
  viewport: { width: 1280, height: 900 },
  permissions: ["clipboard-read", "clipboard-write"],
});

test("engine settings are saved, and applied only when the interruption is confirmed", async ({
  baseURL,
  page,
}) => {
  await page.request.post("/auth/login", {
    headers: { Origin: new URL(baseURL!).origin },
    data: { token: "a".repeat(32) },
  });
  await page.goto("/setting/installation");
  const section = page.getByRole("region", {
    name: "Engine settings",
    exact: true,
  });
  await expect(section).toContainText("dind");
  await expect(section).toContainText("(default)");
  // Its place is here now, so the engine above does not send people away.
  await expect(
    page.getByRole("region", { name: "Docker engine", exact: true }),
  ).not.toContainText("cxz edit");

  const dialog = page.getByRole("dialog");
  await section.getByRole("button", { name: "Edit engine settings" }).click();
  await dialog.getByLabel("Image").fill("docker:30-dind");
  const override = dialog.getByRole("textbox", { name: /Compose override/ });
  const write = async (text: string) => {
    await page.evaluate((text) => navigator.clipboard.writeText(text), text);
    await override.press("Control+a");
    await override.press("Control+v");
  };
  await write('{"services":{"dind":{"volumes":["/:/host"]}}}');
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog.getByRole("alert")).toContainText(
    "volumes of the engine can only be changed on the host",
  );
  await write('{"services":{"dind":{"cpus":2}}}');
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(section).toContainText("The engine is unchanged yet.");
  await expect(section).toContainText("docker:30-dind");

  await section.getByRole("button", { name: "Edit engine settings" }).click();
  await expect(dialog.locator(".view-lines")).toContainText('"cpus":2');
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await expect(dialog).toHaveCount(0);

  // The fixture's engine is running, and is asked about even past the page.
  const status = await page.evaluate(async () => {
    const { revision } = await (await fetch("/host/engine")).json();
    const answer = await fetch("/host/engine/apply", {
      method: "POST",
      body: JSON.stringify({ revision }),
    });
    return answer.status;
  });
  expect(status).toBe(409);
  await section.getByRole("button", { name: "Apply to the engine" }).click();
  await expect(dialog).toContainText("end now");
  await dialog.getByRole("button", { name: "Restart and apply" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(section).toContainText("Engine settings applied.");
});

test("while changes are off, or the override is elsewhere, the page says where to edit", async ({
  baseURL,
  page,
}) => {
  await page.route("**/host/", (route) =>
    route.fulfill({
      json: { changes: false, host: "ready", topics: ["engine"] },
    }),
  );
  await page.route("**/host/engine", (route) =>
    route.fulfill({
      json: {
        mode: "off",
        image: "",
        overridden: true,
        override_locked: "the override is a file outside",
        default_image: "docker:29-dind",
        host_only: ["volumes"],
        revision: "r",
      },
    }),
  );
  await page.request.post("/auth/login", {
    headers: { Origin: new URL(baseURL!).origin },
    data: { token: "a".repeat(32) },
  });
  await page.goto("/setting/installation");
  const section = page.getByRole("region", {
    name: "Engine settings",
    exact: true,
  });
  await expect(section).toContainText("the override is a file outside");
  await expect(section.locator("code")).toHaveText([
    "cxz edit",
    "cxz docker up",
  ]);
  await expect(section.getByRole("button", { name: /Edit|Apply/ })).toHaveCount(
    0,
  );
});
