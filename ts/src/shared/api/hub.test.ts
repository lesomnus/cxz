import { afterEach, expect, it, vi } from "vitest";
import {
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

afterEach(() => vi.unstubAllGlobals());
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

it("makes, lists and revokes access tokens at the hub's origin", async () => {
  const tokens = new HubTokens(origin);
  let fetch = answer(Response.json({ tokens: [] }));
  expect(await tokens.list()).toEqual([]);
  expect(fetch.mock.calls[0]![0]).toBe(`${origin}/hub/tokens`);

  // An earlier hub does not know the route; any other refusal is an error.
  answer(new Response("404 page not found\n", { status: 404 }));
  expect(await tokens.list()).toBeNull();
  answer(new Response("sign in required\n", { status: 401 }));
  await expect(tokens.list()).rejects.toMatchObject({ status: 401 });

  fetch = answer(Response.json({ id: "1", token: "cxzp_1" }, { status: 201 }));
  expect((await tokens.create("laptop", 30)).token).toBe("cxzp_1");
  expect(fetch.mock.calls[0]).toMatchObject([
    `${origin}/hub/tokens`,
    { method: "POST", body: '{"name":"laptop","days":30}' },
  ]);

  fetch = answer(new Response(null, { status: 204 }));
  await tokens.revoke("some id");
  expect(fetch.mock.calls[0]).toMatchObject([
    `${origin}/hub/tokens/some%20id`,
    { method: "DELETE" },
  ]);

  answer(new Response("too many access tokens\n", { status: 409 }));
  await expect(tokens.create("more", 1)).rejects.toMatchObject({
    status: 409,
    message: "too many access tokens",
  });
});

it("does not put an access token on a command line", () => {
  expect(loginCommand(origin)).toBe("cxz hub login https://hub.example");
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
