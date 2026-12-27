import { afterEach, expect, it, vi } from "vitest";
import {
  approvalLink,
  connectionName,
  HubNodes,
  type HubNode,
  HubTokens,
  hubUser,
  joinCommands,
  listIsBehind,
  loginCommand,
  providerSignIn,
  signInMethods,
  tokenExpired,
} from "./hub";
import type { RoutableConnection } from "./routable-connections";

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});
const answer = (response: Response) => {
  const fetch = vi.fn(async (_url: string, _init?: RequestInit) => response);
  vi.stubGlobal("fetch", fetch);
  return fetch;
};
const origin = "https://hub.example";

it.each([
  ["both", Response.json({ token: true, oidc: true }), true, true],
  [
    "the provider only",
    Response.json({ token: false, oidc: true }),
    false,
    true,
  ],
  [
    "a gateway of one owner",
    Response.json({ token: true, oidc: false }),
    true,
    false,
  ],
  [
    "an older gateway",
    new Response("sign in required", { status: 401 }),
    true,
    false,
  ],
  [
    "an app shell",
    new Response("<html>", { headers: { "Content-Type": "text/html" } }),
    true,
    false,
  ],
  ["neither", Response.json({}), true, false],
])("reads how to sign in: %s", async (_, response, token, oidc) => {
  answer(response);
  expect(await signInMethods(origin)).toEqual({ token, oidc });
});

it("falls back to the token when the question gets no answer", async () => {
  vi.stubGlobal("fetch", async () => {
    throw new TypeError("offline");
  });
  expect(await signInMethods(origin)).toEqual({ token: true, oidc: false });
});

it("carries the whole address through the provider", () => {
  const url = new URL(providerSignIn(origin, "/session/a?conn=%40box&seq=1"));
  expect(url.pathname).toBe("/auth/oidc/login");
  expect(url.searchParams.get("return")).toBe("/session/a?conn=%40box&seq=1");
});

it("names a user only when the gateway does", async () => {
  const user = { id: "u", email: "a@b.c", name: "A", admin: true };
  expect(await hubUser(Response.json(user))).toEqual(user);
  expect(await hubUser(Response.json({ id: "u", admin: "yes" }))).toEqual({
    id: "u",
    email: "",
    name: "",
    admin: false,
  });
  expect(await hubUser(new Response(null, { status: 204 }))).toBeUndefined();
  expect(await hubUser(Response.json({}))).toBeUndefined();
});

it("holds a name to the hub's rule", () => {
  for (const name of ["a", "0", "my-box-2", "a".repeat(40)])
    expect(connectionName.test(name)).toBe(true);
  for (const name of [
    "",
    "-a",
    "Box",
    "a b",
    "a_b",
    "é",
    "a".repeat(41),
    "a\n",
  ])
    expect(connectionName.test(name)).toBe(false);
});

it("asks the hub's origin for nodes and passes on what it says", async () => {
  const nodes = new HubNodes(origin);
  let fetch = answer(Response.json({ nodes: [] }));
  expect(await nodes.list(true)).toEqual([]);
  expect(fetch.mock.calls[0]![0]).toBe(`${origin}/hub/nodes?all=true`);

  fetch = answer(new Response(null, { status: 204 }));
  await nodes.remove("some id");
  expect(fetch.mock.calls[0]).toMatchObject([
    `${origin}/hub/nodes/some%20id`,
    { method: "DELETE" },
  ]);

  fetch = answer(Response.json({ id: "some id", name: "laptop" }));
  expect((await nodes.rename("some id", "laptop")).name).toBe("laptop");
  expect(fetch.mock.calls[0]).toMatchObject([
    `${origin}/hub/nodes/some%20id`,
    { method: "PATCH", body: '{"name":"laptop"}' },
  ]);

  fetch = answer(new Response("that name is taken\n", { status: 409 }));
  await expect(nodes.create("box")).rejects.toMatchObject({
    status: 409,
    message: "that name is taken",
  });
  expect(fetch.mock.calls[0]![1]!.body).toBe('{"name":"box"}');
});

const approval = {
  handle: "only-for-the-hub",
  user_code: "ABCD-FGHI",
  verification_uri: "https://account.example/device",
  verification_uri_complete: "https://account.example/device?code=ABCD-FGHI",
  interval: 2,
  expires_in: 90,
};
const request = {
  name: "laptop",
  allow: ["/cxz.Hub/Nodes"],
  scope: "node:00000000-0000-4000-8000-000000000001",
  date_expired: "2027-06-12T11:00:00Z",
};

it("lists and revokes app keys without exposing a key", async () => {
  const tokens = new HubTokens(origin);
  const key = {
    id: "1",
    name: "laptop",
    date_created: "2026-02-01T00:00:00Z",
    allow: request.allow,
    scope: request.scope,
  };
  let fetch = answer(Response.json({ tokens: [key] }));
  expect(await tokens.list()).toEqual([key]);
  expect(tokenExpired(key)).toBe(false);
  expect(fetch.mock.calls[0]![0]).toBe(`${origin}/hub/tokens`);

  answer(new Response("404 page not found\n", { status: 404 }));
  expect(await tokens.list()).toBeNull();
  answer(new Response("sign in required\n", { status: 401 }));
  await expect(tokens.list()).rejects.toMatchObject({ status: 401 });

  fetch = answer(new Response(null, { status: 204 }));
  await tokens.revoke("some id");
  expect(fetch.mock.calls[0]).toMatchObject([
    `${origin}/hub/tokens/some%20id`,
    { method: "DELETE" },
  ]);
});

it("asks roster for the chosen scope and methods and opens only its account page", async () => {
  const api = new HubTokens(origin);
  const { signal } = new AbortController();
  const fetch = answer(Response.json(approval));
  expect(await api.begin(request, signal)).toEqual(approval);
  expect(fetch.mock.calls[0]).toMatchObject([
    `${origin}/hub/tokens/begin`,
    {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(request),
      signal,
    },
  ]);
  expect(approvalLink(approval)).toBe(approval.verification_uri_complete);
  expect(approvalLink({ ...approval, verification_uri_complete: "" })).toBe(
    approval.verification_uri,
  );
  for (const url of [
    "javascript:alert(1)",
    "https://other.example/device",
    "http://account.example/device",
  ]) {
    answer(Response.json({ ...approval, verification_uri_complete: url }));
    await expect(api.begin(request, signal)).rejects.toThrow();
  }
  answer(new Response("approval is unavailable\n", { status: 502 }));
  await expect(api.begin(request, signal)).rejects.toMatchObject({
    status: 502,
    message: "approval is unavailable",
  });
});

it("waits before polling, keeps slow_down and sends only the handle", async () => {
  vi.useFakeTimers();
  const pending = () =>
    Response.json({ error: "authorization_pending" }, { status: 400 });
  const fetch = vi
    .fn()
    .mockResolvedValueOnce(pending())
    .mockResolvedValueOnce(
      Response.json({ error: "slow_down" }, { status: 400 }),
    )
    .mockResolvedValueOnce(pending())
    .mockResolvedValueOnce(Response.json({ token: "rt_test" }));
  vi.stubGlobal("fetch", fetch);
  const { signal } = new AbortController();
  const result = new HubTokens(origin).wait(approval, signal);
  for (const [i, seconds] of [2, 2, 7, 7].entries()) {
    await vi.advanceTimersByTimeAsync(seconds * 1000 - 1);
    expect(fetch).toHaveBeenCalledTimes(i);
    await vi.advanceTimersByTimeAsync(1);
    expect(fetch).toHaveBeenCalledTimes(i + 1);
    expect(fetch.mock.calls[i]).toMatchObject([
      `${origin}/hub/tokens/poll`,
      {
        method: "POST",
        body: JSON.stringify({ handle: approval.handle }),
        signal,
      },
    ]);
  }
  expect(await result).toEqual({ token: "rt_test" });
});

it("stops polling when cancelled, refused, denied or expired", async () => {
  vi.useFakeTimers();
  const api = new HubTokens(origin);
  const fetch = answer(Response.json({ token: "unexpected" }));
  const stop = new AbortController();
  const cancelled = api.wait(approval, stop.signal);
  stop.abort();
  await expect(cancelled).rejects.toMatchObject({ name: "AbortError" });
  const { signal } = new AbortController();
  const stale = api.wait({ ...approval, expires_in: 1 }, signal);
  await vi.advanceTimersByTimeAsync(1000);
  expect(await stale).toEqual({ error: "expired_token" });
  expect(fetch).not.toHaveBeenCalled();
  for (const error of ["access_denied", "expired_token"]) {
    answer(Response.json({ error }, { status: 400 }));
    const pending = api.wait(approval, signal);
    await vi.advanceTimersByTimeAsync(2000);
    expect(await pending).toEqual({ error });
  }
  answer(
    Response.json(
      { error: "refused", error_description: "Incorrect method" },
      { status: 400 },
    ),
  );
  const rejected = expect(api.wait(approval, signal)).rejects.toMatchObject({
    status: 400,
    message: "Incorrect method",
  });
  await vi.advanceTimersByTimeAsync(2000);
  await rejected;
});

it("does not put an access token on a command line", () => {
  expect(loginCommand(origin)).toBe(
    "cxz hub login --token-file - https://hub.example",
  );
});

it("knows an access token whose time is over", () => {
  const token = {
    id: "1",
    name: "laptop",
    date_created: "2026-01-01T00:00:00Z",
    date_expires: "2026-04-01T00:00:00Z",
  };
  const end = Date.parse(token.date_expires);
  expect(tokenExpired(token, end - 1)).toBe(false);
  expect(tokenExpired(token, end)).toBe(true);
});

it("puts flags before the hub, as the command wants them", () => {
  expect(joinCommands("t0k", origin)).toEqual([
    "cxz web join --token t0k https://hub.example",
    "cxz web up",
  ]);
});

it("notices a list that is behind the nodes", () => {
  const node = (id: string, state: HubNode["state"]): HubNode => ({
    id,
    name: id,
    state,
    date_created: "",
  });
  const row = (id: string, target = `attach://${id}`, alias = id) =>
    ({ id, alias, entry: { target } }) as RoutableConnection;
  const configured = row("c", "attach://office");
  expect(listIsBehind([], [configured])).toBe(false);
  expect(listIsBehind([node("a", "pending")], [configured])).toBe(false);
  expect(listIsBehind([node("a", "detached")], [configured])).toBe(true);
  expect(listIsBehind([node("a", "attached")], [configured, row("a")])).toBe(
    false,
  );
  expect(listIsBehind([], [row("a")])).toBe(true);
  // Renamed: the same node by another name.
  expect(
    listIsBehind(
      [node("a", "attached")],
      [configured, row("a", undefined, "old")],
    ),
  ).toBe(true);
});
