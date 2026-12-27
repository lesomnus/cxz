import { afterEach, expect, test, vi } from "vitest";
import type { Connection } from "./connection";
import { changeHost, hostAccess, readHost } from "./host";

const c = { baseUrl: "https://hub.example/c/@box/" } as Connection;
const reply = (body: string, status = 200, type = "application/json") => {
  const fetch = vi.fn(
    async (_url: string, _init?: RequestInit) =>
      new Response(body, { status, headers: { "Content-Type": type } }),
  );
  vi.stubGlobal("fetch", fetch);
  return fetch;
};
afterEach(() => vi.unstubAllGlobals());

test("access is asked of the connection's own gateway", async () => {
  const access = { changes: true, host: "ready", topics: ["share"] };
  const fetch = reply(JSON.stringify(access));
  await expect(hostAccess(c)).resolves.toEqual(access);
  expect(fetch.mock.calls[0]![0]).toBe("https://hub.example/c/@box/host/");
});

test("a missing host endpoint is a refusal, while the sandbox has no gateway", async () => {
  reply("404 page not found", 404, "text/plain");
  await expect(hostAccess(c)).rejects.toThrow("does not provide host settings");
  reply("<!doctype html>", 200, "text/html");
  await expect(hostAccess(c)).rejects.toThrow("does not provide host settings");
  reply("{}");
  await expect(hostAccess(c)).rejects.toThrow("Invalid host settings response");
  const fetch = reply("{}");
  await expect(
    hostAccess({ ...c, inProcess: true } as Connection),
  ).resolves.toBeUndefined();
  expect(fetch).not.toHaveBeenCalled();
});

test("a refusal says why, whoever refused", async () => {
  reply(JSON.stringify({ message: "it is off" }), 403);
  await expect(changeHost(c, "share", {})).rejects.toMatchObject({
    message: "it is off",
    status: 403,
  });
  reply("this connection is not yours\n", 403, "text/plain");
  await expect(readHost(c, "share")).rejects.toMatchObject({
    message: "this connection is not yours",
    status: 403,
  });
  await expect(hostAccess(c)).rejects.toMatchObject({ status: 403 });
});

test("a change is sent as JSON and answers with what it made", async () => {
  const fetch = reply('{"files":[]}');
  await expect(
    changeHost(c, "share", { path: "a" }, "DELETE"),
  ).resolves.toEqual({ files: [] });
  expect(fetch.mock.calls[0]![1]).toMatchObject({
    method: "DELETE",
    body: '{"path":"a"}',
    headers: { "Content-Type": "application/json" },
  });
});
