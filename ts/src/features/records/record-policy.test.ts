import { create } from "@bufbuild/protobuf";
import { expect, test } from "vitest";
import {
  HistoryPolicySchema,
  RetentionTargetSchema,
} from "#gen/cxz/installation_pb";
import {
  recordChoice,
  recordKinds,
  removesRecords,
  targetNotes,
  withRecordChoice,
} from "./record-policy";

const policy = () =>
  create(HistoryPolicySchema, {
    maxMib: 50,
    windowTurns: 7,
    records: { items: [{ category: "work_diff", mib: 0, events: 9 }] },
    effective: [
      { category: "conversation", storage: "disk", mib: 64 },
      { category: "work_detail", storage: "disk", mib: 33 },
      { category: "work_diff", storage: "disk", mib: 0, events: 9 },
      { category: "provider_reply", storage: "off", mib: 1 },
    ],
  });

test("one kind of record is set and nothing else changes", () => {
  const before = policy();
  const next = withRecordChoice(before, "work_detail", "8");
  expect(next).toMatchObject({
    maxMib: 50,
    windowTurns: 7,
    applyToExisting: true,
  });
  expect(before.applyToExisting).toBe(false);
  expect(next.effective).toEqual([]);
  expect(next.records?.items).toMatchObject([
    { category: "work_diff", mib: 0, events: 9 },
    { category: "work_detail", mib: 8 },
  ]);
  expect(before.records?.items).toHaveLength(1);
  // Setting what was already set keeps its other limits.
  expect(
    withRecordChoice(before, "work_diff", "4").records?.items,
  ).toMatchObject([{ category: "work_diff", mib: 4, events: 9 }]);
});

test("a size set elsewhere is offered, and zero is unlimited", () => {
  const detail = recordChoice(policy(), "work_detail");
  expect(detail.value).toBe("33");
  expect(detail.options.map(({ value }) => value)).toContain("33");
  const diff = recordChoice(policy(), "work_diff");
  expect(diff.options.find(({ value }) => value === diff.value)?.label).toBe(
    "Unlimited",
  );
  expect(recordChoice(policy(), "provider_reply").value).toBe("off");
  expect(
    withRecordChoice(policy(), "provider_reply", "disk").records?.items.at(-1),
  ).toMatchObject({ category: "provider_reply", storage: "disk" });
});

test("only a lower limit is said to remove records", () => {
  expect(removesRecords(policy(), "work_detail", "32")).toBe(true);
  expect(removesRecords(policy(), "work_detail", "64")).toBe(false);
  expect(removesRecords(policy(), "work_detail", "0")).toBe(false);
  expect(removesRecords(policy(), "work_diff", "512")).toBe(true);
  expect(removesRecords(policy(), "provider_reply", "off")).toBe(false);
  const off = policy();
  off.disabled = true;
  expect(removesRecords(off, "work_detail", "1")).toBe(false);
});

test("a project that did not take the policy is named", () => {
  const target = (project: string, state: string, message = "") =>
    create(RetentionTargetSchema, { project, state, message });
  expect(
    targetNotes([
      target("one", "applied"),
      target("two", "outdated"),
      target("three", "failed", "unreachable"),
      target("four", "pending"),
    ]),
  ).toEqual([
    "two: its runtime is older than these limits and keeps to the ones it knows.",
    "three: not applied. unreachable",
    "Stopped projects that take it when they start: 1",
  ]);
});

test("the conversation is first and has no off", () => {
  expect(recordKinds()[0]?.category).toBe("conversation");
  expect(
    recordChoice(policy(), "conversation").options.map(({ value }) => value),
  ).not.toContain("off");
});
