import { afterEach, expect, it, vi } from "vitest";
import { accountAlias, HubAccounts } from "./hub-accounts";
import { onRefusal } from "./refusals";

afterEach(() => vi.unstubAllGlobals());
const origin = "https://hub.example";

it("speaks to the hub's own origin about an account", async () => {
  const fetch = vi.fn(
    async (_url: string, _init?: RequestInit) =>
      new Response(null, { status: 204 }),
  );
  vi.stubGlobal("fetch", fetch);
  const api = new HubAccounts(origin);
  await api.add("claude", { alias: "work", name: "Work", description: "" });
  await api.edit("k", { name: "Job" });
  await api.edit("k", { unpin: true });
  await api.remove("k");
  await api.restore("k");
  await api.resolve("k", "n", "node");
  await api.exclude("k", "n", true);
  await api.adopt("k", "n");
  const accounts = `${origin}/hub/accounts`;
  expect(
    fetch.mock.calls.map(([url, init]) => [init!.method, url, init!.body]),
  ).toEqual([
    [
      "POST",
      accounts,
      '{"agent":"claude","alias":"work","name":"Work","description":""}',
    ],
    ["PATCH", `${accounts}/k`, '{"name":"Job"}'],
    ["PATCH", `${accounts}/k`, '{"unpin":true}'],
    ["DELETE", `${accounts}/k`, undefined],
    ["POST", `${accounts}/k/restore`, undefined],
    ["POST", `${accounts}/k/resolve`, '{"node":"n","use":"node"}'],
    ["POST", `${accounts}/k/exclude`, '{"node":"n","excluded":true}'],
    ["POST", `${accounts}/k/adopt`, '{"node":"n"}'],
  ]);
  vi.stubGlobal("fetch", async () => new Response("no\n", { status: 409 }));
  await expect(api.adopt("k", "n")).rejects.toMatchObject({
    status: 409,
    message: "no",
  });
});

it("reports both missing and unauthorized account routes", async () => {
  const api = new HubAccounts(origin);
  const refused: number[] = [];
  const off = onRefusal(({ status }) => refused.push(status));
  vi.stubGlobal("fetch", async () => new Response("no\n", { status: 404 }));
  await expect(api.list()).rejects.toMatchObject({ status: 404 });
  await expect(api.remove("k")).rejects.toMatchObject({ status: 404 });
  // A session that is gone is noticed by whoever watches for that.
  vi.stubGlobal("fetch", async () => new Response("no\n", { status: 401 }));
  await expect(api.list()).rejects.toMatchObject({ status: 401 });
  expect(refused).toEqual([404, 404, 401]);
  off();
});

it("holds an alias to what nodes take", () => {
  for (const good of ["a", "work-2", "a".repeat(63)])
    expect(accountAlias.test(good)).toBe(true);
  for (const bad of ["", "2work", "Work", "a b", "a".repeat(64)])
    expect(accountAlias.test(bad)).toBe(false);
});
