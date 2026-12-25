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
