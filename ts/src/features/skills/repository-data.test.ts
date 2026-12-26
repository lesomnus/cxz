import { expect, test } from "vitest";
import {
  repositoryDecision,
  repositoryItemDetail,
  repositoryItemState,
  repositoryStateNote,
} from "./repository-data";

const item = {
  kind: "skill",
  path: ".claude/skills/review",
  description: "Reviews",
  shadowedBy: "",
  note: "",
  delivered: true,
};

test("only the project's own decision counts", () => {
  const id = (n: number) =>
    new Uint8Array(16).fill(n) as Uint8Array<ArrayBuffer>;
  const policy = {
    projects: [{ project: id(1), enabled: false }] as never,
  };
  expect(repositoryDecision(policy, { id: id(1) })).toBe(false);
  expect(repositoryDecision(policy, { id: id(2) })).toBeUndefined();
  expect(repositoryDecision(policy)).toBeUndefined();
});

test("an item says where it is from and why it is not given", () => {
  expect(repositoryItemState(item)).toBe("Yes");
  expect(repositoryItemDetail(item)).toBe(
    "Skill · .claude/skills/review · Reviews",
  );
  const shadowed = { ...item, delivered: false, shadowedBy: "library" };
  expect(repositoryItemState(shadowed)).toBe("Shadowed");
  expect(repositoryItemDetail(shadowed)).toContain(
    "a skill in the library has the name",
  );
  const outside = { ...item, delivered: false, note: "outside" };
  expect(repositoryItemState(outside)).toBe("No");
  expect(repositoryItemDetail(outside)).toContain("leads outside");
  // A newer Manager may have a reason this page does not know.
  expect(repositoryItemDetail({ ...item, note: "new" })).toContain("new");
});

test("an empty list says why", () => {
  expect(repositoryStateNote({ state: "on", items: [] })).toContain("nothing");
  expect(repositoryStateNote({ state: "on", items: [item] })).toBeUndefined();
  expect(repositoryStateNote({ state: "unavailable", items: [] })).toContain(
    "while the project runs",
  );
});
