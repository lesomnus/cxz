import { Buffer } from "node:buffer";
import { expect, type Page } from "@playwright/test";
import { test } from "../test-support/signed-in.ts";
import { create, toJson } from "@bufbuild/protobuf";
import { TaskSchema, TaskStatus } from "../gen/cxz/task_pb";

test.use({
  viewport: { width: 1440, height: 1000 },
  isMobile: false,
  hasTouch: false,
});

// Keep the changes-only stream open without relying on Task support in the
// browser fixture's project runtime. Initial rows come from List below.
async function readyWatch(page: Page) {
  await page.routeWebSocket("**/rpc-stream/cxz.TaskService/Watch", (socket) => {
    let ready = false;
    socket.onMessage(() => {
      if (ready) return;
      ready = true;
      socket.send(
        JSON.stringify({
          status: 200,
          headers: {
            "content-type": "application/connect+json",
            "cxz-watch-ready": "1",
          },
        }),
      );
    });
  });
  await page.addInitScript(() => {
    const originalFetch = window.fetch.bind(window);
    window.fetch = async (input, init) => {
      const url = input instanceof Request ? input.url : String(input);
      if (
        !new URL(url, location.href).pathname.endsWith("/cxz.TaskService/Watch")
      )
        return originalFetch(input, init);
      const signal =
        init?.signal ?? (input instanceof Request ? input.signal : null);
      let abort: (() => void) | undefined;
      return new Response(
        new ReadableStream<Uint8Array>({
          start(controller) {
            abort = () =>
              controller.error(new DOMException("Aborted", "AbortError"));
            if (signal?.aborted) abort();
            else signal?.addEventListener("abort", abort, { once: true });
          },
          cancel() {
            if (abort) signal?.removeEventListener("abort", abort);
          },
        }),
        {
          headers: {
            "Content-Type": "application/connect+json",
            "cxz-watch-ready": "1",
          },
        },
      );
    };
  });
}

async function cachedRows(page: Page) {
  return page.evaluate(async () => {
    const names = (await indexedDB.databases()).flatMap((db) =>
      db.name?.startsWith("payday/cxz.tasks%3A") ? [db.name] : [],
    );
    let count = 0;
    for (const name of names) {
      count += await new Promise<number>((resolve, reject) => {
        const request = indexedDB.open(name!);
        request.onerror = () => reject(request.error);
        request.onsuccess = () => {
          const db = request.result;
          const rows = db.transaction("rows").objectStore("rows").getAllKeys();
          rows.onsuccess = () => {
            db.close();
            resolve(
              rows.result.filter((key) => String(key).startsWith("cxz.Task/"))
                .length,
            );
          };
          rows.onerror = () => {
            db.close();
            reject(rows.error);
          };
        };
      });
    }
    return count;
  });
}

test("Tasks survive reload while List is pending, reconcile remote changes and are removed on sign-out", async ({
  page,
}) => {
  const value = create(TaskSchema, {
    id: Buffer.from("0000000000008000800b000000000001", "hex"),
    alias: "cached-work",
    name: "Task saved before reload",
    desc: "Full description restored from the cached Task row.",
    priority: 2,
    status: TaskStatus.TODO,
    dateUpdated: { seconds: 1793358000n },
  });
  let hold = false,
    release!: () => void;
  const pending = new Promise<void>((resolve) => {
    release = resolve;
  });
  let getCalls = 0,
    releaseGet!: () => void;
  const getPending = new Promise<void>((resolve) => {
    releaseGet = resolve;
  });
  await page.route("**/cxz.TaskService/Get", async (route) => {
    getCalls++;
    await getPending;
    await route.fulfill({ json: toJson(TaskSchema, value) });
  });
  await readyWatch(page);
  await page.route("**/cxz.TaskService/List", async (route) => {
    if (hold) await pending;
    await route.fulfill({ json: { items: [toJson(TaskSchema, value)] } });
  });
  try {
    await page.goto("/project/demo/task");
    await expect(
      page.getByRole("link", {
        name: "Open task: Task saved before reload",
        exact: true,
      }),
    ).toBeVisible();
    await expect.poll(() => cachedRows(page)).toBe(1);
    hold = true;
    value.name = "Task updated while the browser was away";
    value.dateUpdated = {
      $typeName: "google.protobuf.Timestamp",
      seconds: 1793358001n,
      nanos: 0,
    };
    await page.reload();
    await expect(
      page.getByRole("link", {
        name: "Open task: Task saved before reload",
        exact: true,
      }),
    ).toBeVisible();
    await expect(
      page.getByRole("link", {
        name: "Open task: Task updated while the browser was away",
        exact: true,
      }),
    ).toHaveCount(0);
    await page
      .getByRole("link", {
        name: "Open task: Task saved before reload",
        exact: true,
      })
      .click();
    const detail = page.getByRole("region", {
      name: "Task details",
      exact: true,
    });
    const title = detail.getByRole("textbox", { name: "Title", exact: true });
    await expect(title).toHaveValue("Task saved before reload");
    await expect(
      detail.getByRole("textbox", { name: "Description", exact: true }),
    ).toHaveValue("Full description restored from the cached Task row.");
    await expect(
      detail.getByText("Loading task…", { exact: true }),
    ).toHaveCount(0);
    expect(getCalls).toBe(0);
    await title.fill("Keep this draft while the server updates");
    release();
    await expect(
      detail.getByText(
        "This task was updated elsewhere. Reload to edit its latest version.",
      ),
    ).toBeVisible();
    await expect(title).toHaveValue("Keep this draft while the server updates");
    await detail
      .getByRole("button", { name: "Reload latest task", exact: true })
      .click();
    await expect.poll(() => getCalls).toBe(1);
    await expect(title).toHaveValue("Keep this draft while the server updates");
    releaseGet();
    await expect(title).toHaveValue("Task updated while the browser was away");
    await page.goBack();
    await expect(
      page.getByRole("link", {
        name: "Open task: Task updated while the browser was away",
        exact: true,
      }),
    ).toBeVisible();
    await expect(
      page.getByRole("link", {
        name: "Open task: Task saved before reload",
        exact: true,
      }),
    ).toHaveCount(0);
    await page.getByRole("button", { name: "Profile", exact: true }).click();
    await page.getByRole("menuitem", { name: "Sign out", exact: true }).click();
    await expect(page.getByLabel("Web access token")).toBeVisible();
    await expect.poll(() => cachedRows(page)).toBe(0);
  } finally {
    release();
    releaseGet();
  }
});

test("Tasks remain live when IndexedDB is unavailable", async ({ page }) => {
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await page.addInitScript(() => {
    Object.defineProperty(window, "indexedDB", {
      value: {
        open() {
          throw new DOMException("Storage is blocked", "SecurityError");
        },
      },
    });
  });
  await readyWatch(page);
  await page.route("**/cxz.TaskService/List", async (route) => {
    const value = create(TaskSchema, {
      id: Buffer.from("0000000000008000800b000000000002", "hex"),
      alias: "live-only",
      name: "Live task without browser storage",
      priority: 2,
      status: TaskStatus.TODO,
    });
    await route.fulfill({ json: { items: [toJson(TaskSchema, value)] } });
  });
  await page.goto("/project/demo/task");
  await expect(
    page.getByRole("link", {
      name: "Open task: Live task without browser storage",
      exact: true,
    }),
  ).toBeVisible();
  expect(errors).toEqual([]);
});

test("Tasks kept under an unescaped name are deleted", async ({ page }) => {
  const disks = () =>
    page.evaluate(async () =>
      (await indexedDB.databases()).flatMap((db) => db.name ?? []),
    );
  await readyWatch(page);
  await page.route("**/cxz.TaskService/List", (route) =>
    route.fulfill({ json: { items: [] } }),
  );
  await page.goto("/settings");
  const left = "payday/cxz.tasks:https://127.0.0.1:18081:somebody";
  await page.evaluate(
    (names) =>
      Promise.all(
        names.map(
          (name) =>
            new Promise<void>((resolve, reject) => {
              const request = indexedDB.open(name);
              request.onerror = () => reject(request.error);
              request.onsuccess = () => {
                request.result.close();
                resolve();
              };
            }),
        ),
      ),
    [left, "another"],
  );
  expect(await disks()).toContain(left);
  await page.goto("/project/demo/task");
  await expect.poll(disks).not.toContain(left);
  expect(await disks()).toContain("another");
});

for (const status of ["delivery_unknown", "accepted"]) {
  test(`a review request whose delivery is ${status} ${status === "accepted" ? "is reported as sent" : "warns and is not reported as sent"}`, async ({
    page,
  }) => {
    const value = create(TaskSchema, {
      id: Buffer.from("0000000000008000800b000000000003", "hex"),
      alias: "left-work",
      name: "Task of an earlier run",
      priority: 2,
      status: TaskStatus.IN_PROGRESS,
      assignee: "session",
      assigneeRun: "earlier-run",
      dateUpdated: { seconds: 1793358000n },
    });
    await readyWatch(page);
    await page.route("**/cxz.TaskService/Get", (route) =>
      route.fulfill({ json: toJson(TaskSchema, value) }),
    );
    await page.route("**/cxz.TaskService/List", (route) =>
      route.fulfill({ json: { items: [toJson(TaskSchema, value)] } }),
    );
    const sends: string[] = [];
    await page.route("**/cxz.SessionService/Send", (route) => {
      const { clientId } = route.request().postDataJSON();
      sends.push(clientId);
      return route.fulfill({ json: { clientId, status } });
    });
    await page.goto("/project/demo/task");
    await page
      .getByRole("link", { name: `Open task: ${value.name}`, exact: true })
      .click();
    const detail = page.getByRole("region", {
      name: "Task details",
      exact: true,
    });
    await detail
      .getByRole("button", { name: "Request task review", exact: true })
      .click();
    const modal = page.getByRole("dialog", {
      name: "Request task review?",
      exact: true,
    });
    await modal.getByRole("button", { name: "Send", exact: true }).click();
    const sent = detail.getByText("Task review request sent to demo-chat.", {
      exact: true,
    });
    if (status === "accepted") {
      await expect(modal).toHaveCount(0);
      await expect(sent).toBeVisible();
    } else {
      await expect(modal.getByRole("alert")).toContainText(
        "Delivery to the agent could not be confirmed. Inspect the conversation before sending it again.",
      );
      await expect(sent).toHaveCount(0);
    }
    expect(sends).toHaveLength(1);
  });
}
