import { create } from "@bufbuild/protobuf";
import { expect, it } from "vitest";
import { SkillActivationSchema, SkillSchema } from "#gen/cxz/skill_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import type { HubSkillList } from "#src/shared/api/hub-skills.ts";
import type { SkillArchive } from "#src/shared/content/skill-files.ts";
import { projectId } from "#src/shared/api/project-id.ts";
import { isHeld, projectSkills, withSource } from "./skill-data";
import { heldAt } from "./use-hub-hold";

const id = (n: number) => new Uint8Array(16).fill(n);
const web = projectId({ id: id(1) });

it("tells a project's own decision from its default, another project's and a session's", () => {
  const skills = [
    create(SkillSchema, { name: "deploy", enabled: true }),
    create(SkillSchema, { name: "review" }),
  ];
  const decide = (skill: string, value: object) =>
    create(SkillActivationSchema, { skill: { name: skill }, ...value });
  const activations = [
    decide("deploy", { project: { id: id(1) }, enabled: false }),
    decide("review", { project: { id: id(2) }, enabled: true }),
    decide("review", { session: { id: id(3) }, enabled: true }),
  ];
  expect(projectSkills(skills, activations, web)).toMatchObject([
    { id: "deploy", inherited: true, decision: false },
    { id: "review", inherited: false, decision: undefined },
  ]);
});

it("knows what the hub brings to one node, and what it leaves alone there", () => {
  const list = {
    skills: [
      { name: "a", nodes: [{ node: "x", status: "synced" }] },
      { name: "b", nodes: [{ node: "y", status: "synced" }] },
      { name: "c", nodes: [{ node: "x", status: "conflict" }] },
    ],
    nodes: [],
  } as unknown as HubSkillList;
  const held = heldAt(list, "x");
  expect([...held]).toEqual([
    ["a", "synced"],
    ["c", "conflict"],
  ]);
  expect(["a", "b", "c"].map((name) => isHeld(held.get(name)))).toEqual([
    true,
    false,
    false,
  ]);
});

it("asks for an archive by its bytes, or by a URL with what was seen there", async () => {
  const ask = (archive: SkillArchive, digest?: string) =>
    withSource({} as Connection, archive, digest, async (source) => source);
  expect(
    (await ask({ data: new Blob([new Uint8Array([1])]) }, "sha256:x")).body,
  ).toEqual({ case: "embedded", value: new Uint8Array([1]) });
  const url = "https://example.com/x.zip";
  expect((await ask({ url })).body).toEqual({
    case: "ref",
    value: { url, digest: "" },
  });
  expect((await ask({ url }, "sha256:x")).body).toMatchObject({
    value: { digest: "sha256:x" },
  });
});
