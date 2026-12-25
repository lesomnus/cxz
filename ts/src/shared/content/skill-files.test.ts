import { expect, it } from "vitest";
import { maxSkillBytes, readSkill } from "./skill-files";

const bytes = (text: string) => new TextEncoder().encode(text);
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
    { path: "SKILL.md", data: bytes(skill), executable: false },
    { path: "scripts/run.sh", data: bytes("#!/bin/sh\n"), executable: true },
    { path: "assets/a.bin", data: new Uint8Array([0, 255]), executable: false },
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
