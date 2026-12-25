import { expect, test } from "@playwright/test";

// A real hub and a real gateway attached to it, in front of a Manager's own
// account service. Only the logins are missing.
test("an account kept at the hub is on the node, which keeps what is its own", async ({
  page,
  request,
}) => {
  const held = async () => (await request.get("/fixture/accounts")).json();
  await page.goto("/setting/connection");
  await page.getByLabel("Web access token").fill("a".repeat(32));
  await page.getByRole("button", { name: "Connect", exact: true }).click();
  const section = page.getByRole("region", { name: "Your accounts" });
  await expect(section).toContainText("No accounts yet.");

  // From the page: only a browser sends a Secure cookie to a loopback address.
  const node = await page.evaluate(async () => {
    const made = await fetch("/hub/nodes", {
      method: "POST",
      body: JSON.stringify({ name: "box" }),
    });
    return made.json();
  });
  const joined = await request.post("/attach/join", {
    headers: { Authorization: `Bearer ${node.join_token}` },
  });
  const { token } = await joined.json();
  await request.post("/fixture/register", {
    form: { agent: "claude", alias: "spare", name: "Spare" },
  });

  // Added while the node is away, and there once it attaches.
  const dialog = page.getByRole("dialog");
  await section.getByRole("button", { name: "Add account" }).click();
  await dialog.getByLabel("Alias").fill("My Work");
  await dialog.getByRole("button", { name: "Add account" }).click();
  await expect(dialog.getByRole("alert")).toContainText("1–63 lowercase");
  await dialog.getByLabel("Alias").fill("work");
  await dialog.getByLabel("Display name").fill("Work");
  await dialog.getByRole("button", { name: "Add account" }).click();
  await expect(dialog).toHaveCount(0);
  const mine = section.getByRole("table", { name: "Your accounts" });
  const work = mine.getByRole("row", { name: /work/ });
  await expect(work).toContainText("box: once it attaches");
  // Nothing tells the page of what happens elsewhere, and it asks every five
  // seconds while nothing is on its way. It also asks when it is looked at again.
  const sees = (text: string) =>
    expect(async () => {
      await page.evaluate(() =>
        document.dispatchEvent(new Event("visibilitychange")),
      );
      await expect(work).toContainText(text, { timeout: 500 });
    }).toPass({ timeout: 15_000 });
  await request.post("/fixture/attach", { form: { credential: token } });
  await sees("box: each session logs in");
  expect(await held()).toEqual({ work: "Work", spare: "Spare" });

  await work.getByRole("button", { name: "Controls for work" }).click();
  await page.getByRole("menuitem", { name: "Edit" }).click();
  await dialog.getByLabel("Display name").fill("Job");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect.poll(held).toMatchObject({ work: "Job" });

  // What only the node has is taken up when asked to.
  const local = section.getByRole("table", {
    name: "Accounts on one node only",
  });
  await local.getByRole("button", { name: "Controls for spare" }).click();
  await page.getByRole("menuitem", { name: "Keep at the hub" }).click();
  await expect(mine.getByRole("row", { name: /spare/ })).toContainText(
    "box: each session logs in",
  );
  await expect(local).toHaveCount(0);

  // Changed on the node: told, not replaced, until somebody says so.
  await request.post("/fixture/rename", {
    form: { alias: "work", name: "Mine" },
  });
  await sees("box: changed there");
  await work.getByRole("button", { name: "box: changed there" }).click();
  await expect(dialog).toContainText("On the node: work · Mine");
  await dialog.getByRole("button", { name: "Use the hub's version" }).click();
  await expect.poll(held).toMatchObject({ work: "Job" });
  await expect(work).toContainText("box: each session logs in");

  // Not used there, then used there again; and the same for removing it.
  await work.getByRole("button", { name: /^box:/ }).click();
  await dialog
    .getByRole("button", { name: "Do not use it on this node" })
    .click();
  await expect(work).toContainText("box: not used there");
  expect(await held()).toMatchObject({ work: "Job (retired)" });
  await work.getByRole("button", { name: /^box:/ }).click();
  await dialog.getByRole("button", { name: "Use it on this node" }).click();
  await expect(work).toContainText("box: each session logs in");
  for (const name of ["work", "spare"]) {
    await mine.getByRole("button", { name: `Controls for ${name}` }).click();
    await page.getByRole("menuitem", { name: "Remove" }).click();
    await dialog.getByRole("button", { name: "Remove", exact: true }).click();
    await expect(dialog).toHaveCount(0);
  }
  await expect(work).toContainText("removed from the hub");
  await expect(work).toContainText("box: retired");
  await expect
    .poll(held)
    .toEqual({ work: "Job (retired)", spare: "Spare (retired)" });
  await mine.getByRole("button", { name: "Controls for work" }).click();
  await page.getByRole("menuitem", { name: "Restore" }).click();
  await expect(work).toContainText("box: each session logs in");
  expect(await held()).toMatchObject({ work: "Job" });

  // The other tests of this hub start without nodes.
  await page.evaluate(
    (id) => fetch(`/hub/nodes/${id}`, { method: "DELETE" }),
    node.id,
  );
});
