import { afterEach, describe, expect, it, vi } from "vitest";
import { askHub } from "./hub";
import {
  noteRefusal,
  onRefusal,
  type Refusal,
  RefusalChecks,
  refusedConnection,
} from "./refusals";
import { rpcFetch } from "./stream-fetch";

const seen: Refusal[] = [];
const stop = onRefusal((refusal) => seen.push(refusal));
afterEach(() => {
  seen.length = 0;
  vi.unstubAllGlobals();
});
const answer = (status: number, type = "text/plain; charset=utf-8") =>
  new Response("no", { status, headers: { "Content-Type": type } });

describe("gateway refusals", () => {
  it("come from calls, streams and the hub's own routes", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => answer(401)),
    );
    await rpcFetch("https://hub.test/c/x/cxz.ProjectService/List", {
      headers: { "Content-Type": "application/json" },
    });
    await rpcFetch("https://hub.test/cxz.ProjectService/Watch", {
      headers: { "Content-Type": "application/connect+json" },
    });
    await expect(askHub("https://hub.test/hub/nodes", {})).rejects.toThrow();
    expect(seen).toEqual([
      { status: 401, url: "https://hub.test/c/x/cxz.ProjectService/List" },
      { status: 401, url: "https://hub.test/cxz.ProjectService/Watch" },
      { status: 401, url: "https://hub.test/hub/nodes" },
    ]);
  });
  it("are not what the Manager refuses, nor failures", () => {
    const url = "https://hub.test/cxz.ProjectService/List";
    noteRefusal(url, answer(401, "application/json"));
    noteRefusal(url, answer(403, "application/connect+json"));
    noteRefusal(url, answer(503));
    noteRefusal(url, answer(200));
    expect(seen).toEqual([]);
  });
  it("name the connection they are about, and none for the hub itself", () => {
    const hub = { baseUrl: "https://hub.test" };
    const one = { baseUrl: "https://hub.test/c/1" };
    const ten = { baseUrl: "https://hub.test/c/10" };
    const all = [hub, one, ten];
    expect(refusedConnection(all, "https://hub.test/c/10/auth/status")).toBe(
      ten,
    );
    expect(refusedConnection(all, "https://hub.test/hub/nodes")).toBe(
      undefined,
    );
  });
  it("stop listening when asked to", () => {
    const listener = vi.fn();
    onRefusal(listener)();
    noteRefusal("https://hub.test/", answer(401));
    expect(listener).not.toHaveBeenCalled();
    stop();
  });
});

describe("refusal checks", () => {
  it("ask once at a time, and not again soon after a contradiction", async () => {
    let now = 0;
    const checks = new RefusalChecks(1000, () => now);
    let settle!: (nothing: boolean) => void;
    const ask = vi.fn(
      () => new Promise<boolean>((resolve) => (settle = resolve)),
    );
    const first = checks.run("session", ask);
    void checks.run("session", ask);
    expect(ask).toHaveBeenCalledOnce();
    settle(true);
    await first;
    await checks.run("session", ask);
    expect(ask).toHaveBeenCalledOnce();
    void checks.run("another", ask);
    expect(ask).toHaveBeenCalledTimes(2);
    now = 1000;
    void checks.run("session", ask);
    expect(ask).toHaveBeenCalledTimes(3);
  });
  it("ask again at the next refusal when nothing was answered", async () => {
    const checks = new RefusalChecks();
    const ask = vi.fn(async () => {
      throw new Error("offline");
    });
    await checks.run("session", ask);
    await checks.run("session", ask);
    expect(ask).toHaveBeenCalledTimes(2);
  });
});
