import { clone, create } from "@bufbuild/protobuf";
import {
  HistoryPolicySchema,
  RetentionTargetSchema,
} from "#gen/cxz/installation_pb";
import type { Connection } from "#src/shared/api/connection.ts";

/** The default limits, and a save that one project's old runtime cannot follow. */
export function recordsFixture(c: Connection) {
  let policy = create(HistoryPolicySchema, {
    records: {},
    effective: [
      ["conversation", 64],
      ["work_detail", 32],
      ["work_diff", 8],
      ["work_summary", 16],
      ["turn_metrics", 8],
      ["provider_stream", 20],
      ["diagnostic", 4],
    ].map(([category, mib]) => ({
      category: String(category),
      storage: "disk",
      mib: Number(mib),
    })),
  });
  policy.effective.push(
    ...create(HistoryPolicySchema, {
      effective: [{ category: "provider_reply", storage: "off" }],
    }).effective,
  );
  c.installation.retention = async () => clone(HistoryPolicySchema, policy);
  c.installation.saveRetention = async ({ retention }) => {
    const next = create(HistoryPolicySchema, retention);
    next.effective = policy.effective.map((item) => ({
      ...item,
      ...next.records?.items.find((set) => set.category === item.category),
      storage:
        next.records?.items.find((set) => set.category === item.category)
          ?.storage || item.storage,
    }));
    policy = clone(HistoryPolicySchema, next);
    next.targets = [
      create(RetentionTargetSchema, { project: "cxz", state: "applied" }),
      create(RetentionTargetSchema, {
        project: "website",
        state: "failed",
        message: "connection refused",
      }),
    ];
    return next;
  };
}
