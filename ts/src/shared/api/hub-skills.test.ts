import { afterEach, expect, it, vi } from "vitest";
import {
  HubSkills,
  type HubSkill,
  maxSkillBytes,
  readSkill,
  unsettled,
} from "./hub-skills";

afterEach(() => vi.unstubAllGlobals());
const origin = "https://hub.example";

function file(path: string, content: BlobPart, directory = "review") {
  const value = new File([content], path.split("/").at(-1)!);
  Object.defineProperty(value, "webkitRelativePath", {
    value: directory && `${directory}/${path}`,
  });
  return value;
}
const skill = "---\nname: review\ndescription: Reviews\n---\nBody\n";

it("reads a skill out of a directory", async () => {
  const read = await readSkill([
    file("SKILL.md", skill),
    file("scripts/run.sh", "#!/bin/sh\n"),
    file("assets/a.bin", new Uint8Array([0, 255])),
    file(".git/HEAD", "ref"),
    file("assets/.DS_Store", "x"),
  ]);
  expect(read.name).toBe("review");
  expect(read.bytes).toBe(skill.length + 12);
  expect(read.files).toEqual([
    { path: "SKILL.md", data: btoa(skill), executable: false },
    { path: "scripts/run.sh", data: btoa("#!/bin/sh\n"), executable: true },
    { path: "assets/a.bin", data: "AP8=", executable: false },
  ]);
});

it("reads files picked by themselves, and a file of another system", async () => {
  const crlf = skill.replaceAll("\n", "\r\n");
  const read = await readSkill([
    file("SKILL.md", crlf, ""),
    file("b.md", "", ""),
  ]);
  expect(read.name).toBe("review");
  expect(read.files.map(({ path }) => path)).toEqual(["SKILL.md", "b.md"]);
});

it.each([
  ["no SKILL.md", [file("nested/SKILL.md", skill)], "no SKILL.md"],
  ["no frontmatter", [file("SKILL.md", "# Review")], "does not begin"],
  ["no name", [file("SKILL.md", "---\na: b\n---\n")], "does not begin"],
  ["broken YAML", [file("SKILL.md", "---\n: [\n---\n")], "does not begin"],
  [
    "too large",
    [file("SKILL.md", skill), file("big", new Uint8Array(maxSkillBytes))],
    "at most",
  ],
])("refuses a skill with %s", async (_, files, message) => {
  await expect(readSkill(files)).rejects.toThrow(message);
});

it("speaks to the hub's own origin about a skill", async () => {
  const fetch = vi.fn(
    async (_url: string, _init?: RequestInit) =>
      new Response(null, { status: 204 }),
  );
  vi.stubGlobal("fetch", fetch);
  const api = new HubSkills(origin);
  await api.put("review", []);
  await api.enable("review", true);
  await api.remove("review");
  await api.resolve("review", "n", "node");
  await api.adopt("review", "n");
  expect(
    fetch.mock.calls.map(([url, init]) => [init!.method, url, init!.body]),
  ).toEqual([
    ["PUT", `${origin}/hub/skills/review`, '{"files":[]}'],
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
