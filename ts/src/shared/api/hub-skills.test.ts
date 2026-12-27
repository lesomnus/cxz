import { afterEach, expect, it, vi } from "vitest";
import { HubSkills, type HubSkill, unsettled } from "./hub-skills";

afterEach(() => vi.unstubAllGlobals());
const origin = "https://hub.example";

it("speaks to the hub's own origin about a skill", async () => {
  const fetch = vi.fn(
    async (_url: string, _init?: RequestInit) =>
      new Response(null, { status: 204 }),
  );
  vi.stubGlobal("fetch", fetch);
  const api = new HubSkills(origin);
  await api.put("review", [
    { path: "SKILL.md", data: new Uint8Array([0, 255]), executable: false },
  ]);
  await api.enable("review", true);
  await api.remove("review");
  await api.resolve("review", "n", "node");
  await api.adopt("review", "n");
  expect(
    fetch.mock.calls.map(([url, init]) => [init!.method, url, init!.body]),
  ).toEqual([
    [
      "PUT",
      `${origin}/hub/skills/review`,
      '{"files":[{"path":"SKILL.md","data":"AP8=","executable":false}]}',
    ],
    ["PATCH", `${origin}/hub/skills/review`, '{"enabled":true}'],
    ["DELETE", `${origin}/hub/skills/review`, undefined],
    [
      "POST",
      `${origin}/hub/skills/review/resolve`,
      '{"node":"n","use":"node"}',
    ],
    ["POST", `${origin}/hub/skills/review/adopt`, '{"node":"n"}'],
  ]);
  vi.stubGlobal("fetch", async () => new Response("no\n", { status: 409 }));
  await expect(api.adopt("review", "n")).rejects.toMatchObject({
    status: 409,
    message: "no",
  });
});

it("puts what needs a decision first", () => {
  const nodes = (["synced", "detached", "conflict"] as const).map(
    (status, i) => ({ node: String(i), status }),
  );
  expect(
    unsettled({ nodes } as unknown as HubSkill).map(({ status }) => status),
  ).toEqual(["conflict", "detached"]);
});

it("sends what is large ahead, once", async () => {
  const calls: [string, unknown][] = [];
  let gone = false;
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    const { body } = init;
    calls.push([
      `${init.method} ${url.slice(origin.length)}`,
      body instanceof Blob ? body.size : JSON.parse(body as string),
    ]);
    if (body instanceof Blob)
      return Response.json({ digest: `sha256:${calls.length}` });
    if (gone) {
      gone = false;
      return new Response("not here any more", { status: 409 });
    }
    return Response.json({});
  });
  const api = new HubSkills(origin);
  const size = 5 * 1024 * 1024;
  await api.inspect(new Blob(["abc"]), "x");
  const large = new Blob([new Uint8Array(size + 1)]);
  await api.inspect(large);
  await new HubSkills(origin).putArchive("a", large, "a", true);
  gone = true;
  await api.putArchive("a", large, "a");
  const at = "/hub/skill-archives";
  expect(calls).toEqual([
    [`POST ${at}`, { archive: "YWJj", path: "x" }],
    [`POST ${at}`, size + 1],
    [`POST ${at}`, { digest: "sha256:2" }],
    ["PUT /hub/skills/a", { digest: "sha256:2", path: "a", enabled: true }],
    ["PUT /hub/skills/a", { digest: "sha256:2", path: "a" }],
    [`POST ${at}`, size + 1],
    ["PUT /hub/skills/a", { digest: "sha256:6", path: "a" }],
  ]);

  calls.length = 0;
  const file = { path: "a", data: new Uint8Array(size), executable: true };
  await api.put("b", [file]);
  expect(calls).toEqual([
    [`POST ${at}`, expect.any(Number)],
    ["PUT /hub/skills/b", { digest: "sha256:1", packed: true }],
  ]);
});
