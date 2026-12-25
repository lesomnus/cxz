import { clone, create, isFieldSet } from "@bufbuild/protobuf";
import {
  type HistoryPolicy,
  HistoryPolicySchema,
  type RecordCategory,
  RecordCategorySchema,
  RecordCategoriesSchema,
  type RetentionTarget,
} from "#gen/cxz/installation_pb";
import { t } from "#src/shared/i18n/i18n.ts";

/** The categories somebody would want to set, in the order they are shown. */
export const recordKinds = () => [
  {
    category: "conversation",
    name: t("Conversation"),
    detail: t("Whole turns are removed, the oldest first."),
  },
  {
    category: "work_detail",
    name: t("Tool input and output"),
    detail: t(
      "Old contents are removed. That it was done, and on what, stays.",
    ),
  },
  {
    category: "work_diff",
    name: t("File changes"),
    detail: t("Old contents are removed. Which files changed stays."),
  },
  {
    category: "work_summary",
    name: t("Work done"),
    detail: t("The oldest tool runs are removed."),
  },
  {
    category: "turn_metrics",
    name: t("Usage per turn"),
    detail: t("The oldest usage reports are removed."),
  },
  {
    category: "provider_stream",
    name: t("Provider stream, verbatim"),
    detail: t(
      "The oldest lines are removed. The conversation made from them stays.",
    ),
  },
  {
    category: "provider_reply",
    name: t("Provider replies, verbatim"),
    detail: t("Applies to what is recorded from now on."),
  },
  {
    category: "diagnostic",
    name: t("Diagnostics"),
    detail: t("The oldest are removed."),
  },
];

const sizes = [1, 4, 8, 16, 32, 64, 128, 256, 512];

export const sizeLabel = (mib: number) =>
  mib ? t("{size} MiB", { size: mib }) : t("Unlimited");

const find = (items: readonly RecordCategory[] | undefined, category: string) =>
  items?.find((item) => item.category === category);

/** What a kind of record can be set to, and what it is set to now. */
export function recordChoice(policy: HistoryPolicy, category: string) {
  const now = find(policy.effective, category);
  if (category === "provider_reply")
    return {
      value: now?.storage === "off" ? "off" : "disk",
      options: [
        { value: "off", label: t("Not recorded") },
        { value: "disk", label: t("Recorded") },
      ],
    };
  const mib = now?.mib ?? 0;
  const known = [...new Set([...sizes, mib])]
    .filter((size) => size > 0)
    .sort((a, b) => a - b);
  return {
    value: String(mib),
    options: [...known, 0].map((size) => ({
      value: String(size),
      label: sizeLabel(size),
    })),
  };
}

/** The policy with one kind of record set, and everything else as it was. */
export function withRecordChoice(
  policy: HistoryPolicy,
  category: string,
  value: string,
): HistoryPolicy {
  const next = clone(HistoryPolicySchema, policy);
  // Answers, not settings.
  next.effective = [];
  next.targets = [];
  // The dialog said so.
  next.applyToExisting = true;
  next.records ??= create(RecordCategoriesSchema);
  let item = find(next.records.items, category);
  if (!item) {
    item = create(RecordCategorySchema, { category });
    next.records.items.push(item);
  }
  if (category === "provider_reply") item.storage = value;
  else item.mib = Number(value);
  return next;
}

/** Whether this choice removes records that are there now. */
export function removesRecords(
  policy: HistoryPolicy,
  category: string,
  value: string,
) {
  if (policy.disabled || category === "provider_reply") return false;
  const now = find(policy.effective, category);
  const before =
    now && isFieldSet(now, RecordCategorySchema.field.mib) ? now.mib : 0;
  const after = Number(value);
  return after > 0 && (before === 0 || after < before);
}

/** What to say of the projects a save did not reach. */
export function targetNotes(targets: readonly RetentionTarget[]) {
  const notes = targets.flatMap(({ project, state, message }) =>
    state === "outdated"
      ? t(
          "{name}: its runtime is older than these limits and keeps to the ones it knows.",
          { name: project },
        )
      : state === "failed"
        ? t("{name}: not applied. {message}", { name: project, message })
        : [],
  );
  const waiting = targets.filter(({ state }) => state === "pending").length;
  if (waiting)
    notes.push(
      t("Stopped projects that take it when they start: {count}", {
        count: waiting,
      }),
    );
  return notes;
}
