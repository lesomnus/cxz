import { expect, test } from "@playwright/test";
import { expectAPIError } from "../test-support/client-errors";

function gate() {
  let release!: () => void;
  const promise = new Promise<void>((resolve) => {
    release = resolve;
  });
  return { promise, release };
}
async function signIn(page: import("@playwright/test").Page) {
  await page.request.post("/auth/login", {
    headers: { Origin: "https://127.0.0.1:18081" },
    data: { token: "a".repeat(32) },
  });
  // End the stream to exercise reconnects after the initial load too.
  await page.route("**/cxz.SessionService/Events", (route) =>
    route.fulfill({
      contentType: "application/connect+json",
      body: Buffer.from([2, 0, 0, 0, 2, 123, 125]),
    }),
  );
}

for (const empty of [false, true]) {
  test(`initial conversation loading stages finish for ${empty ? "empty" : "populated"} history and stay finished on reconnect`, async ({
    page,
  }) => {
    const session = gate(),
      history = gate();
    try {
      await signIn(page);
      let streamRequests = 0;
      page.on("request", (request) => {
        if (request.url().endsWith("/cxz.SessionService/Events"))
          streamRequests++;
      });
      await page.route("**/cxz.SessionService/History", (route) =>
        route.fulfill({ json: {} }),
      );
      // Hold both ways to resolve a deep link. Otherwise the inventory
      // can supply the session before the individual lookup returns.
      await page.route("**/cxz.SessionService/{Get,List}", async (route) => {
        await session.promise;
        await route.continue();
      });
      await page.route("**/cxz.SessionService/Transcript", async (route) => {
        await history.promise;
        await route.fulfill({
          json: {
            events: empty
              ? []
              : [{ seq: "1", kind: "assistant", text: "Loaded response" }],
            snapshotSeq: "4",
          },
        });
      });
      await page.goto("/session/demo-chat");
      const pane = page.getByRole("region", {
        name: "Conversation",
        exact: true,
      });
      await expect(
        page.getByRole("status").filter({ hasText: "Loading session…" }),
      ).toBeVisible();
      await expect(pane).toHaveAttribute("aria-busy", "true");
      session.release();
      await expect(
        page.getByRole("status").filter({ hasText: "Loading conversation…" }),
      ).toBeVisible();
      await expect(pane).toHaveAttribute("aria-busy", "true");
      history.release();
      await expect(pane).toHaveAttribute("aria-busy", "false");
      await expect(
        page
          .getByRole("status")
          .filter({ hasText: /Loading (session|conversation)/ }),
      ).toHaveCount(0);
      await expect(
        pane.getByText("Loaded response", { exact: true }),
      ).toHaveCount(empty ? 0 : 1);
      await expect.poll(() => streamRequests).toBeGreaterThan(1);
      await expect(pane).toHaveAttribute("aria-busy", "false");
    } finally {
      session.release();
      history.release();
      await page.unrouteAll({ behavior: "wait" });
    }
  });
}

test("initial load failures stay local and automatic retries recover", async ({
  page,
}) => {
  const retry = gate();
  try {
    await signIn(page);
    let requests = 0;
    let recovering = false;
    await page.route("**/cxz.SessionService/Transcript", async (route) => {
      requests++;
      if (!recovering)
        return route.fulfill({
          status: 503,
          json: { code: "unavailable", message: "Temporarily offline" },
        });
      await retry.promise;
      await route.fulfill({ json: { snapshotSeq: "4" } });
    });
    await page.goto("/session/demo-chat");
    const status = page
      .getByRole("status")
      .filter({ hasText: "Retrying conversation…" });
    await expect(status).toBeVisible();
    await expect(status).toContainText("Temporarily offline");
    await expect(
      page.getByRole("button", {
        name: "Errors",
        exact: true,
        includeHidden: true,
      }),
    ).not.toHaveAttribute("data-active", "true");
    await expect.poll(() => requests).toBeGreaterThan(1);
    recovering = true;
    await expect(
      page.getByRole("status").filter({ hasText: "Loading conversation…" }),
    ).toBeVisible();
    retry.release();
    await expect(page.locator(".transcript")).toHaveAttribute(
      "aria-busy",
      "false",
    );
    await expect(status).toHaveCount(0);
  } finally {
    retry.release();
    await page.unrouteAll({ behavior: "wait" });
  }
});

for (const resolved of [true, false]) {
  test(`initial catch-up ${resolved ? "never flashes resolved" : "preserves unresolved"} approvals from a stale catalog`, async ({
    page,
  }) => {
    await signIn(page);
    const request = {
      seq: "1",
      runId: "run",
      kind: "approval",
      text: "Bash",
      requestId: "permission",
      payload: Buffer.from(
        JSON.stringify({
          input: { command: "git push <img src=x onerror=alert(1)>" },
        }),
      ).toString("base64"),
    };
    await page.addInitScript(() => {
      (window as any).approvalFlashed = false;
      new MutationObserver(() => {
        if (
          document.querySelector(
            "[data-approval-controls] button:not(:disabled)",
          )
        )
          (window as any).approvalFlashed = true;
      }).observe(document, { childList: true, subtree: true });
    });
    await page.route("**/cxz.SessionService/Get", async (route) => {
      const response = await route.fetch();
      const json = await response.json();
      json.status = {
        runId: "run",
        state: "waiting_input",
        lastSeq: "1",
        pending: [request],
      };
      await route.fulfill({ response, json });
    });
    await page.route("**/cxz.SessionService/Transcript", (route) =>
      route.fulfill({
        json: { snapshotSeq: "1", events: [request] },
      }),
    );
    await page.route("**/cxz.SessionService/History", async (route) => {
      const after = Number(route.request().postDataJSON().afterSeq ?? 0);
      if (after >= 3) return route.fulfill({ json: {} });
      // Resolving history arrives well after the automatic-approval UI grace.
      await new Promise((resolve) => setTimeout(resolve, 350));
      await route.fulfill({
        json: {
          events: [
            ...(resolved
              ? [
                  {
                    seq: "2",
                    runId: "run",
                    requestId: "permission",
                    kind: "approval_resolved",
                    text: "allowed",
                  },
                ]
              : []),
            {
              seq: "3",
              runId: "run",
              kind: "state",
              text: resolved ? "idle" : "waiting_input",
            },
          ],
        },
      });
    });
    await page.goto("/session/demo-chat");
    await expect(page.locator(".transcript")).toHaveAttribute(
      "aria-busy",
      "false",
    );
    if (resolved) {
      await page.waitForTimeout(250);
      await expect(
        page.getByRole("button", { name: "Allow", exact: true }),
      ).toBeDisabled();
      await expect(
        page.getByRole("button", { name: "Deny", exact: true }),
      ).toBeDisabled();
      await expect(page.locator("[data-approval-controls]")).toHaveAttribute(
        "data-pending-count",
        "0",
      );
      expect(await page.evaluate(() => (window as any).approvalFlashed)).toBe(
        false,
      );
    } else {
      await expect(
        page.getByRole("button", { name: "Allow", exact: true }),
      ).toBeEnabled();
      await expect(
        page.getByRole("button", { name: "Deny", exact: true }),
      ).toBeEnabled();
      // What is being allowed is on the page, not behind a hover, and is text.
      const summary = page.locator("[data-approval-summary]");
      await expect(summary).toBeVisible();
      await expect(summary.locator("strong")).toHaveText("Bash");
      await expect(summary.locator("code")).toHaveText(
        "git push <img src=x onerror=alert(1)>",
      );
      await expect(summary.locator("img")).toHaveCount(0);
    }
  });
}

test("a session of a sleeping project says so and wakes it", async ({
  page,
}) => {
  await signIn(page);
  let awake = false;
  let starts = 0;
  const project = () => ({
    id: Buffer.alloc(16, "p").toString("base64"),
    alias: "idle",
    name: "Idle project",
    workspace: "/workspace",
    status: awake
      ? { containerState: "CONTAINER_STATE_RUNNING", provisionStep: "ready" }
      : { containerState: "CONTAINER_STATE_STOPPED", provisionStep: "asleep" },
  });
  const session = () => ({
    id: Buffer.alloc(8, "s").toString("base64"),
    runtimeId: "session",
    alias: "demo-chat",
    agent: "claude",
    project: project(),
    status: { state: awake ? "idle" : "interrupted", lastSeq: "1" },
  });
  await page.route("**/cxz.*/Watch", () => {});
  await page.route("**/cxz.ProjectService/List", (route) =>
    route.fulfill({ json: { items: [project()] } }),
  );
  await page.route("**/cxz.ProjectService/Get", (route) =>
    route.fulfill({ json: project() }),
  );
  await page.route("**/cxz.SessionService/List", (route) =>
    route.fulfill({ json: { items: [session()] } }),
  );
  await page.route("**/cxz.SessionService/Get", (route) =>
    route.fulfill({ json: session() }),
  );
  await page.route("**/cxz.SessionService/History", (route) =>
    route.fulfill({ json: {} }),
  );
  await page.route("**/cxz.SessionService/Transcript", (route) =>
    awake
      ? route.fulfill({
          json: {
            events: [{ seq: "1", kind: "assistant", text: "Kept response" }],
            snapshotSeq: "1",
          },
        })
      : route.fulfill({
          status: 400,
          json: { code: "failed_precondition", message: "project is asleep" },
        }),
  );
  await page.route("**/cxz.ProjectService/Start", (route) => {
    if (starts++ === 0)
      return route.fulfill({
        status: 400,
        json: { code: "failed_precondition", message: "no node has room" },
      });
    awake = true;
    return route.fulfill({ json: project() });
  });
  await page.goto("/session/demo-chat");
  const notice = page
    .getByRole("status")
    .filter({ hasText: "This session's project is asleep." });
  await expect(notice).toBeVisible();
  await expect(notice).not.toContainText("failed_precondition");
  const wake = notice.getByRole("button", { name: "Wake project" });
  await wake.click();
  await expect(notice).toContainText("no node has room");
  await wake.click();
  await expect(page.locator(".transcript")).toContainText("Kept response");
  await expect(notice).toHaveCount(0);
  expect(starts).toBe(2);
  await page.unrouteAll({ behavior: "ignoreErrors" });
});
