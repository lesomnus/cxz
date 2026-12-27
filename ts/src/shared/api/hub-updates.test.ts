import { afterEach, expect, it, vi } from "vitest";
import {
  canUpdate,
  HubUpdates,
  type NodeUpdate,
  UpdateRefused,
  versionName,
} from "./hub-updates";

afterEach(() => vi.unstubAllGlobals());
const origin = "https://hub.example";
const answer = (response: Response) => {
  const fetch = vi.fn(async (_url: string, _init?: RequestInit) => response);
  vi.stubGlobal("fetch", fetch);
  return fetch;
};
const asked = (fetch: ReturnType<typeof answer>) => {
  const [url, init] = fetch.mock.calls[0];
  return [init?.method ?? "GET", url, init?.body];
};

it("lists node versions and reports a failed request", async () => {
  const fetch = answer(Response.json({ nodes: [{ id: "n" }] }));
  expect(await new HubUpdates(origin).list(true)).toEqual([{ id: "n" }]);
  expect(asked(fetch)).toEqual([
    "GET",
    `${origin}/hub/updates?all=true`,
    undefined,
  ]);
  answer(new Response("no such page", { status: 404 }));
  await expect(new HubUpdates(origin).list(false)).rejects.toMatchObject({
    status: 404,
  });
});

it("starts one node, one's own, or everybody's", async () => {
  const api = new HubUpdates(origin);
  for (const [run, body] of [
    [() => api.start("n"), { node: "n" }],
    [() => api.startAll(false), { all: true }],
    [() => api.startAll(true), { all: true, everybody: true }],
  ] as const) {
    const fetch = answer(Response.json({ updates: [], left_out: [] }));
    await run();
    expect(asked(fetch)).toEqual([
      "POST",
      `${origin}/hub/updates`,
      JSON.stringify(body),
    ]);
  }
});

it("cancels one, or what is left of a sequence", async () => {
  const api = new HubUpdates(origin);
  let fetch = answer(new Response(null, { status: 202 }));
  await api.cancel("a/b");
  expect(asked(fetch).slice(0, 2)).toEqual([
    "DELETE",
    `${origin}/hub/updates/a%2Fb`,
  ]);
  fetch = answer(new Response(null, { status: 202 }));
  await api.cancelSequence("s");
  expect(asked(fetch)[1]).toBe(`${origin}/hub/updates/sequence/s`);
});

it("tells a refusal by its code", async () => {
  answer(
    Response.json({ code: "not_consented", reason: "no" }, { status: 409 }),
  );
  const refused = await new HubUpdates(origin).start("n").catch((e) => e);
  expect(refused).toBeInstanceOf(UpdateRefused);
  expect(refused).toMatchObject({
    code: "not_consented",
    message: "no",
    status: 409,
  });
  answer(new Response("the hub's store is unavailable", { status: 503 }));
  const failed = await new HubUpdates(origin).start("n").catch((e) => e);
  expect(failed).not.toBeInstanceOf(UpdateRefused);
  expect(failed.message).toBe("the hub's store is unavailable");
});

it("offers an update only where the node takes one", () => {
  const node: NodeUpdate = {
    id: "n",
    name: "box",
    state: "attached",
    status: { running: {}, mode: "hub" },
  };
  const update = {
    id: "u",
    state: "pending",
    target: "latest",
    date_created: "",
    date_expires: "",
    date_updated: "",
  } as const;
  expect(canUpdate(node)).toBe(true);
  // It is asked when it is back.
  expect(canUpdate({ ...node, state: "detached" })).toBe(true);
  expect(canUpdate({ ...node, state: "suspended" })).toBe(false);
  expect(canUpdate({ ...node, status: undefined })).toBe(false);
  expect(
    canUpdate({
      ...node,
      status: { running: {}, mode: "self", refuses: "not_consented" },
    }),
  ).toBe(false);
  expect(canUpdate({ ...node, update })).toBe(false);
  expect(
    canUpdate({
      ...node,
      update: { ...update, state: "failed", date_finished: "now" },
    }),
  ).toBe(true);
});

it("names a version, or the build it is", () => {
  expect(versionName({ version: "v1.2.3", revision: "a" })).toBe("v1.2.3");
  expect(versionName({ revision: "0123456789abcdef" })).toBe(
    "source-0123456789ab",
  );
  expect(versionName({})).toBe("");
});
