import { expect, test, type Page } from "@playwright/test";

const gateway = {
  config_path: "/home/me/.local/state/cxz/web.json",
  origin: "https://cxz.example:7350",
  published: "0.0.0.0:7350",
  tls: true,
  token_file: "/home/me/it's/web-token",
  token_present: true,
  certificate_names: ["cxz.example"],
  certificate_expires: "2020-01-02T00:00:00Z",
  state: "running",
  needs_refresh: true,
  applied: { listen: "0.0.0.0:7350", origin: "https://cxz.example:7350" },
  editable: true,
  revision: "r1",
};

async function open(page: Page, baseURL: string, changes: boolean) {
  await page.route("**/host/", (route) =>
    route.fulfill({ json: { changes, host: "ready", topics: ["gateway"] } }),
  );
  await page.request.post("/auth/login", {
    headers: { Origin: new URL(baseURL).origin },
    data: { token: "a".repeat(32) },
  });
  await page.goto("/setting/installation");
  return page.getByRole("region", { name: "Web gateway", exact: true });
}

test("the gateway's addresses are saved, and applied on the host", async ({
  baseURL,
  page,
}) => {
  let current: object = gateway;
  const sent: unknown[] = [];
  await page.route("**/host/gateway", async (route) => {
    if (route.request().method() === "PUT") {
      const body = route.request().postDataJSON();
      sent.push(body);
      if (body.origin.startsWith("http:"))
        return route.fulfill({
          status: 422,
          json: { message: "origin must use https" },
        });
      current = {
        ...gateway,
        origin: body.origin,
        published: body.listen,
        pending: ["host_changes", "listen", "origin"],
        revision: "r2",
      };
    }
    return route.fulfill({ json: current });
  });
  const section = await open(page, baseURL!, true);
  await expect(section).toContainText("cxz.example");
  await expect(section).toContainText("The certificate has expired.");
  await expect(section).toContainText("older than the Manager");
  await expect(section).not.toContainText(/not applied yet/i);
  await expect(section.locator("code").first()).toHaveText(
    "(umask 077; openssl rand -hex 32 > '/home/me/it'\\''s/web-token')",
  );

  await section.getByRole("button", { name: "Change addresses" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("this page's address stops working");
  await dialog.getByLabel("Browser address").fill("http://cxz.example");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog.getByRole("alert")).toContainText("must use https");
  await dialog.getByLabel("Browser address").fill("https://cxz.example:8443");
  await dialog.getByLabel("Listens on").fill("0.0.0.0:8443");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(section.locator("p[role=status]")).toContainText("cxz web up");
  await expect(section).toContainText(
    "it still serves https://cxz.example:7350 on 0.0.0.0:7350",
  );
  await expect(section).toContainText("not applied yet: host_changes. Run");
  expect(sent[1]).toEqual({
    listen: "0.0.0.0:8443",
    origin: "https://cxz.example:8443",
    revision: "r1",
  });
});

test("while changes are off, or without a web.json, addresses are only shown", async ({
  baseURL,
  page,
}) => {
  let current = gateway;
  await page.route("**/host/gateway", (route) =>
    route.fulfill({ json: current }),
  );
  const section = await open(page, baseURL!, false);
  await expect(section).toContainText("0.0.0.0:7350");
  const change = section.getByRole("button", { name: "Change addresses" });
  await expect(change).toHaveCount(0);
  await expect(section.locator("code").last()).toHaveText("cxz web up");
  await page.unroute("**/host/");
  current = { ...gateway, editable: false };
  await open(page, baseURL!, true);
  await expect(section).toContainText("There is no web.json");
  await expect(change).toHaveCount(0);
});
