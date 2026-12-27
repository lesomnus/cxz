import { expect, test } from "@playwright/test";
import { reset, signIn } from "./hub.ts";

test.beforeEach(({ request }) => reset(request));

// A real hub and a real gateway of the node. What the node's Manager makes of
// the request is said from here.
test("a node is updated from the hub once its host agreed to that", async ({
  page,
  request,
}) => {
  await signIn(page);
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
  const node = JSON.parse(
    (await ask("/hub/nodes", "POST", { name: "workshop" })).text,
  );
  const joined = await request.post("/attach/join", {
    headers: { Authorization: `Bearer ${node.join_token}` },
  });
  const { token } = await joined.json();
  await request.post("/fixture/attach", { form: { credential: token } });

  const table = page.getByRole("table", { name: "Updates of nodes" });
  const row = table.getByRole("row", { name: /^workshop/ });
  await expect(row).toContainText("Updates by itself");
  await expect(row).toContainText("source-aaaaaaaaaaaa");
  await expect(row.getByRole("button")).toHaveCount(0);
  const refused = await ask("/hub/updates", "POST", { node: node.id });
  expect(refused.status).toBe(409);
  expect(refused.text).toContain("not_consented");

  await request.post("/fixture/update-mode", { form: { mode: "hub" } });
  await expect(row).toContainText("From this hub");
  const controls = row.getByRole("button", {
    name: "Update controls for workshop",
  });
  const start = async () => {
    await controls.click();
    await page.getByRole("menuitem", { name: "Update" }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog).toContainText("once its running turns are over");
    await dialog.getByRole("button", { name: "Update", exact: true }).click();
    await expect(dialog).toHaveCount(0);
  };
  await start();
  await expect(row).toContainText("waiting until it is idle");
  await request.post("/fixture/update", {
    form: { state: "waiting", turns: "2" },
  });
  await expect(row).toContainText("waiting for 2 turns");
  await controls.click();
  await page.getByRole("menuitem", { name: "Cancel the update" }).click();
  await expect(row).toContainText("cancelled");

  await page.getByRole("button", { name: "Update all of mine" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("none after one that fails");
  await dialog.getByRole("button", { name: "Update", exact: true }).click();
  await expect(row).toContainText("waiting until it is idle");
  await request.post("/fixture/update", { form: { state: "applying" } });
  await expect(row).toContainText("being updated");
  await expect(row.getByRole("button")).toHaveCount(0);
  await request.post("/fixture/update", { form: { state: "succeeded" } });
  await expect(row).toContainText("source-bbbbbbbbbbbb updated");

  expect((await ask(`/hub/nodes/${node.id}`, "DELETE")).status).toBe(204);
});
