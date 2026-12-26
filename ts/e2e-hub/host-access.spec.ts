import { expect, test } from "@playwright/test";

// The hub's gateway leaves host changes off and the node's has them on, as each
// one's own configuration says. Both are real gateways.
test("each gateway decides by itself whether its host is changed from a browser", async ({
  page,
  request,
}) => {
  await page.goto("/setting/installation");
  await page.getByLabel("Web access token").fill("a".repeat(32));
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  const section = page.getByRole("region", {
    name: "Changes from the web",
    exact: true,
  });
  await expect(section).toContainText("Off");
  await expect(section).toContainText('"host_changes": true');

  // From the page: only a browser sends a Secure cookie to a loopback address.
  const ask = (path: string, method: string, body?: object) =>
    page.evaluate(
      async ([path, method, body]) => {
        const answer = await fetch(path, { method, body });
        return { status: answer.status, text: await answer.text() };
      },
      [path, method, body && JSON.stringify(body)] as [
        string,
        string,
        string | undefined,
      ],
    );
  const off = await ask("/host/anything", "PUT", {});
  expect(off.status).toBe(403);
  expect(off.text).toContain("set host_changes");

  const node = JSON.parse(
    (await ask("/hub/nodes", "POST", { name: "workshop" })).text,
  );
  const joined = await request.post("/attach/join", {
    headers: { Authorization: `Bearer ${node.join_token}` },
  });
  const { token } = await joined.json();
  await request.post("/fixture/attach", { form: { credential: token } });
  const access = `/c/${node.id}/host/`;
  await expect
    .poll(async () => (await ask(access, "GET")).text)
    .toContain('"changes":true');
  // Let through to the host, which has no such topic.
  expect((await ask(`${access}anything`, "PUT", {})).status).toBe(404);

  // A program that shows a token gets neither, wherever it asks.
  const made = JSON.parse(
    (await ask("/hub/tokens", "POST", { name: "ci" })).text,
  );
  for (const path of ["/host/", access, `${access}anything`]) {
    const refused = await request.get(path, {
      headers: { Authorization: `Bearer ${made.token}` },
    });
    expect(refused.status()).toBe(403);
  }

  await page.goto("/setting/installation?conn=%40workshop");
  await expect(section).toContainText("Allowed");

  await ask(`/hub/tokens/${made.id}`, "DELETE");
  expect((await ask(`/hub/nodes/${node.id}`, "DELETE")).status).toBe(204);
});
