import { afterEach, expect, it, vi } from "vitest";
import {
  isHub,
  reconcileConnections,
  webConnectionCatalog,
} from "./routable-connections";

afterEach(() => vi.unstubAllGlobals());
const origin = "https://hub.example";
const row = (name: string, transport: string, target = `attach://${name}`) => ({
  name,
  transport,
  target,
});
function serve(...answers: (object[] | Error)[]) {
  const fetch = vi.fn(async () => {
    const next = answers.length > 1 ? answers.shift()! : answers[0]!;
    if (next instanceof Error) throw next;
    return Response.json({ items: next });
  });
  vi.stubGlobal("fetch", fetch);
  return fetch;
}

it("tells a hub to sign in at from an installation to use", async () => {
  serve([
    row("local", "hub", origin),
    row("box", "gateway"),
    row("other", "origin", "https://elsewhere.example"),
    row("ssh", "ssh"),
  ]);
  const rows = await webConnectionCatalog(origin).load();
  expect(rows.map((item) => [item.handle, isHub(item)])).toEqual([
    ["@local", true],
    ["@box", false],
  ]);
  expect(rows[0]!.baseUrl).toBe(origin);
});

it("asks once until it is told that the list changed", async () => {
  const hub = [row("local", "hub", origin)];
  const fetch = serve(
    hub,
    [...hub, row("box", "gateway")],
    new Error("offline"),
  );
  const catalog = webConnectionCatalog(origin);
  await catalog.load();
  expect(await catalog.load()).toHaveLength(1);
  expect(fetch).toHaveBeenCalledTimes(1);
  await catalog.refresh();
  expect(await catalog.load()).toHaveLength(2);
  expect(fetch).toHaveBeenCalledTimes(2);
  // What is known outlives a question nobody answered.
  await expect(catalog.refresh()).rejects.toThrow();
  expect(await catalog.load()).toHaveLength(2);
});

it("keeps the connections a new list did not change", async () => {
  serve(
    [row("a", "gateway"), row("b", "gateway"), row("c", "gateway")],
    [
      row("a", "gateway"),
      row("c", "gateway", "attach://another"),
      row("d", "gateway"),
    ],
  );
  const catalog = webConnectionCatalog(origin);
  const before = await catalog.load();
  await catalog.refresh();
  const next = await catalog.load();
  const { connections, added, removed } = reconcileConnections(before, next);
  expect(connections[0]).toBe(before[0]);
  expect(added.map((item) => item.alias)).toEqual(["c", "d"]);
  expect(removed).toEqual([before[1], before[2]]);
  expect(reconcileConnections(connections, connections)).toMatchObject({
    added: [],
    removed: [],
  });
});
