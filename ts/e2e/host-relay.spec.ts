import { expect, test, type Page } from "@playwright/test";

const relay = {
  listen: "0.0.0.0:7349",
  state: "running",
  image: "cxz:1",
  manager_image: "cxz:1",
  needs_refresh: false,
  root_fingerprint: "SHA256:abc",
  clients: [
    {
      serial: "7231",
      label: "laptop",
      issued: "2020-01-01T00:00:00Z",
      expires: "2999-01-01T00:00:00Z",
      revoked: false,
    },
    {
      serial: "7232",
      label: "lost phone",
      issued: "2020-01-01T00:00:00Z",
      expires: "2999-01-01T00:00:00Z",
      revoked: true,
    },
  ],
};

async function open(page: Page, baseURL: string, changes: boolean) {
  await page.route("**/host/", (route) =>
    route.fulfill({ json: { changes, host: "ready", topics: ["relay"] } }),
  );
  await page.request.post("/auth/login", {
    headers: { Origin: new URL(baseURL).origin },
    data: { token: "a".repeat(32) },
  });
  await page.goto("/setting/installation");
  return page.getByRole("region", { name: "Remote access", exact: true });
}

test("the relay is stopped after a confirmation, and started again", async ({
  baseURL,
  page,
}) => {
  let state = "running";
  let fail = true;
  await page.route("**/host/relay", (route) =>
    route.fulfill({ json: { ...relay, state } }),
  );
  await page.route("**/host/relay/*", (route) => {
    expect(route.request().method()).toBe("POST");
    if (fail) {
      fail = false;
      return route.fulfill({ status: 409, json: { message: "it is busy" } });
    }
    state = route.request().url().endsWith("/stop") ? "exited" : "running";
    return route.fulfill({ json: { ...relay, state } });
  });
  const section = await open(page, baseURL!, true);
  await section.getByRole("button", { name: "Stop", exact: true }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("is disconnected");
  await dialog.getByRole("button", { name: "Stop" }).click();
  await expect(dialog.getByRole("alert")).toContainText("it is busy");
  await dialog.getByRole("button", { name: "Stop" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(section).toContainText("Relay stopped.");
  await section.getByRole("button", { name: "Start", exact: true }).click();
  await expect(section).toContainText("Relay started.");
});

test("whom the relay lets in is shown, and changed on the host only", async ({
  baseURL,
  page,
}) => {
  let current: object = relay;
  await page.route("**/host/relay", (route) =>
    route.fulfill({ json: current }),
  );
  const section = await open(page, baseURL!, false);
  const clients = section.getByRole("list", { name: "Client certificates" });
  await expect(clients.getByRole("listitem", { name: "laptop" })).toContainText(
    "Valid",
  );
  await expect(
    clients.getByRole("listitem", { name: "lost phone" }),
  ).toContainText("Revoked");
  await expect(clients.getByRole("button")).toHaveCount(0);
  await expect(
    section.getByRole("button", { name: "Stop", exact: true }),
  ).toHaveCount(0);
  await expect(section).toContainText("cxz expose revoke SERIAL");

  await page.unroute("**/host/");
  current = { ...relay, state: "exited", image: "cxz:0" };
  await open(page, baseURL!, true);
  await expect(section).toContainText("older than the Manager");
  await expect(
    section.getByRole("button", { name: "Start", exact: true }),
  ).toBeDisabled();
  current = { state: "not installed", needs_refresh: false };
  await page.reload();
  await expect(section).toContainText("Not set up");
  await expect(
    section.getByRole("button", { name: "Start", exact: true }),
  ).toHaveCount(0);
});
