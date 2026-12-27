import { test, expect } from "@playwright/test";
import { projectFixture } from "../test-support/projects.ts";

function stream(rows) {
  const frames = rows.map((row) => {
    const body = Buffer.from(JSON.stringify(row));
    const header = Buffer.alloc(5);
    header.writeUInt32BE(body.length, 1);
    return Buffer.concat([header, body]);
  });
  return Buffer.concat([...frames, Buffer.from([2, 0, 0, 0, 2, 123, 125])]);
}

// Exercise the real app and RPC decoder. Large approval metadata and local
// scroll effects are absent from an already populated component preview.
async function openConversation(page, largePayload = false) {
  const payload = Buffer.from(
    JSON.stringify({
      params: { _meta: { arguments: "x".repeat(192 * 1024) } },
    }),
  ).toString("base64");
  const events = Array.from({ length: 2400 }, (_, index) => {
    const seq = index + 1;
    const kind =
      largePayload && seq % 16 === 0
        ? "approval"
        : seq % 2
          ? "input"
          : "assistant";
    return {
      seq: String(seq),
      kind,
      runId: "run",
      timeMs: String(1710000000000 + seq),
      text:
        kind === "approval"
          ? "mcpServer/elicitation/request"
          : `Recorded ${kind} ${seq}`,
      ...(kind === "approval" ? { payload } : {}),
    };
  });
  const id = (name) => Buffer.from(name.padEnd(16, "0")).toString("base64");
  const project = {
    id: projectFixture().id,
    alias: "project",
    name: "Project",
    listed: true,
    status: { state: "running" },
  };
  const session = {
    id: id("fixture"),
    runtimeId: "fixture",
    alias: "fixture",
    name: "Fixture",
    agent: "codex",
    project,
    listed: true,
    status: { lastSeq: "2400", runId: "run", state: "idle" },
  };
  const requests = [];
  await page.route("**/auth/status", (route) => route.fulfill({ json: {} }));
  await page.route("**/cxz.*/*", async (route) => {
    const { origin, pathname: path } = new URL(route.request().url());
    const raw = route.request().postDataBuffer();
    const q = raw?.length
      ? JSON.parse((raw[0] === 0 ? raw.subarray(5) : raw).toString())
      : {};
    const send = (json) => route.fulfill({ json });
    const sendStream = (rows) =>
      route.fulfill({
        contentType: "application/connect+json",
        body: stream(rows),
      });
    if (path === "/cxz.ConnectionService/List")
      return send({
        items: [
          {
            name: "local",
            target: origin,
            transport: "origin",
            isDefault: true,
          },
        ],
      });
    if (path === "/cxz.ProjectService/List") return send({ items: [project] });
    if (path === "/cxz.ProjectService/Get") return send(project);
    if (path === "/cxz.ProjectService/Watch")
      return sendStream([
        { snapshotComplete: true, items: [{ id: project.id, value: project }] },
      ]);
    if (path === "/cxz.SessionService/List") return send({ items: [session] });
    if (path === "/cxz.SessionService/Get") return send(session);
    if (path === "/cxz.SessionService/Watch")
      return sendStream([
        { snapshotComplete: true, items: [{ id: session.id, value: session }] },
      ]);
    if (
      path === "/cxz.SessionService/Events" ||
      path === "/cxz.SessionService/AuxEvents"
    )
      return sendStream([]);
    if (path === "/cxz.SessionService/Transcript") {
      requests.push(q);
      if (q.beforeSeq && q.limit > 1)
        await new Promise((resolve) => setTimeout(resolve, 150));
      const eligible = events.filter(
        (e) =>
          (!q.beforeSeq || Number(e.seq) < Number(q.beforeSeq)) &&
          (!q.afterSeq || Number(e.seq) > Number(q.afterSeq)),
      );
      const rows = q.afterSeq
        ? eligible.slice(0, q.limit)
        : eligible.slice(-q.limit);
      const first = Number(rows[0]?.seq ?? 0),
        last = Number(rows.at(-1)?.seq ?? 0);
      return send({
        events: rows,
        snapshotSeq: "2400",
        hasOlder: first > 1,
        hasNewer: last < 2400,
        precedingInput: events
          .filter((e) => e.kind === "input" && Number(e.seq) < first)
          .at(-1),
      });
    }
    if (path === "/cxz.SessionService/EventDetails")
      return send({ events: events.filter((e) => e.seq === q.seq) });
    return send({});
  });
  const errors = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await page.goto("/");
  await page
    .locator('[data-session-navigation][href="/session/fixture"]')
    .click();
  await expect(page.locator(".virtual-messages")).toBeVisible();
  await page.waitForFunction(
    () => document.querySelector(".transcript").scrollTop > 0,
  );
  // Let the initial live-arrival motion settle before measuring historical positions.
  await page.waitForTimeout(600);
  return { requests, errors };
}

test("large Transcript pages stay responsive and preserve the reading anchor", async ({
  page,
}) => {
  const { requests, errors } = await openConversation(page, true);
  const previousFirst = await page
    .locator(".virtual-messages")
    .getAttribute("data-first");
  const result = await page.evaluate(async () => {
    const pane = document.querySelector(".transcript");
    pane.scrollTop = 0;
    for (let i = 0; i < 3; i++) await new Promise(requestAnimationFrame);
    const bounds = pane.getBoundingClientRect();
    const anchor = [...pane.querySelectorAll("[data-row]")].find(
      (row) =>
        row.getBoundingClientRect().bottom > bounds.top &&
        row.getBoundingClientRect().top < bounds.bottom,
    );
    const id = anchor.dataset.row;
    const top = anchor.getBoundingClientRect().top - bounds.top;
    const started = performance.now();
    const frames = [];
    let previous = started;
    for (let i = 0; i < 120; i++) {
      await new Promise(requestAnimationFrame);
      const now = performance.now();
      frames.push(now - previous);
      previous = now;
    }
    const retained = pane.querySelector(`[data-row="${id}"]`);
    return {
      duration: performance.now() - started,
      longestFrame: Math.max(...frames),
      retained: !!retained,
      drift: retained
        ? retained.getBoundingClientRect().top - bounds.top - top
        : null,
      rows: pane.querySelectorAll("[data-row]").length,
    };
  });
  expect(result.duration).toBeLessThan(10000);
  expect(result.longestFrame).toBeLessThan(1500);
  expect(result.retained).toBe(true);
  // Newly mounted estimates may settle by a fraction of a line, never a page.
  expect(Math.abs(result.drift)).toBeLessThan(12);
  expect(result.rows).toBeLessThan(50);
  await expect
    .poll(async () =>
      Number(
        await page.locator(".virtual-messages").getAttribute("data-first"),
      ),
    )
    .toBeLessThan(Number(previousFirst));
  expect(
    requests.filter((q) => q.beforeSeq && q.limit > 1).length,
  ).toBeGreaterThan(0);
  expect(requests.length).toBeLessThan(8);
  expect(errors).toEqual([]);
});

test("real conversation scroll fades stay local to their overlays", async ({
  page,
}) => {
  const { errors } = await openConversation(page);
  const pane = page.locator(".transcript");
  const scrollbar = page.getByRole("scrollbar", {
    name: "Conversation scroll",
  });
  const bottom = page.locator(".transcript-fade-bottom");
  const top = page.locator(".transcript-fade-top");
  await expect(bottom).toHaveCSS("opacity", "0");
  await scrollbar.press("PageUp");
  await expect(bottom).toHaveCSS("opacity", "1");
  await expect(top).toHaveCSS("opacity", "1");
  await expect
    .poll(() => bottom.evaluate((el) => el.getBoundingClientRect().height))
    .toBeGreaterThan(0);
  // Scroll animation values must not inherit through message/card subtrees.
  // Updating them on the common parent makes every card recalculate styles.
  const result = await page.evaluate(async () => {
    const pane = document.querySelector(".transcript");
    const area = pane.parentElement;
    const properties = [
      "--top-fade-height",
      "--top-fade-opacity",
      "--bottom-fade-height",
      "--bottom-fade-opacity",
    ];
    let sharedWrites = 0;
    const observer = new MutationObserver((records) => {
      sharedWrites += records.length;
    });
    observer.observe(area, { attributes: true, attributeFilter: ["style"] });
    try {
      for (let i = 0; i < 40; i++) {
        pane.scrollTop = Math.max(
          0,
          pane.scrollHeight - pane.clientHeight - 1500 - i * 80,
        );
        await new Promise(requestAnimationFrame);
      }
      return {
        sharedWrites,
        inherited: properties.map((name) =>
          getComputedStyle(pane).getPropertyValue(name),
        ),
        rows: pane.querySelectorAll("[data-row]").length,
      };
    } finally {
      observer.disconnect();
    }
  });
  expect(result.sharedWrites).toBe(0);
  expect(result.inherited).toEqual(["", "", "", ""]);
  expect(result.rows).toBeLessThan(50);
  await scrollbar.press("End");
  await expect
    .poll(() =>
      pane.evaluate((el) => el.scrollHeight - el.clientHeight - el.scrollTop),
    )
    .toBeLessThan(2);
  await expect(bottom).toHaveCSS("opacity", "0");
  expect(errors).toEqual([]);
});
