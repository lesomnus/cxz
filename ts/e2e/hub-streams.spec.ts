import { expect, test } from "@playwright/test";

test("a hub can still answer calls with two live inventories", async ({
  page,
  baseURL,
}) => {
  const login = await page.request.post("/auth/login", {
    headers: { Origin: baseURL! },
    data: { token: "a".repeat(32) },
  });
  expect(login.ok()).toBeTruthy();

  // Only the catalogue is synthetic. The TLS fixture serves the same Manager
  // through its origin and through /c/@local. Both have a project, a session
  // and a notification subscription, all of which stay open.
  await page.route("**/cxz.ConnectionService/List", (route) =>
    route.fulfill({
      json: {
        items: [
          {
            name: "home",
            transport: "origin",
            target: baseURL,
            isDefault: true,
          },
          { name: "local", transport: "gateway", target: "attach://local" },
        ],
      },
    }),
  );
  const opened = new Set<string>();
  const record = (url: string) => {
    const path = new URL(url).pathname;
    if (/\/(Watch|Listen)$/.test(path)) opened.add(path);
  };
  page.on("response", (response) => {
    if (response.ok()) record(response.url());
  });
  page.on("websocket", (socket) => {
    socket.once("framereceived", () => record(socket.url()));
  });
  await page.goto("/session");
  await expect.poll(() => opened.size).toBe(6);
  const status = await page.evaluate(async () => {
    const response = await fetch("/c/@local/cxz.ProjectService/List", {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        "Connect-Protocol-Version": "1",
      },
      body: "{}",
      signal: AbortSignal.timeout(5000),
    });
    return response.status;
  });
  expect(status).toBe(200);
});
