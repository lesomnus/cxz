import { useContext } from "react";
import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import type { SnapshotSource } from "#src/features/session/model/event-source.ts";
import type { LoadEventDetails } from "#src/features/session/model/session-history.ts";
import { DetailTabs, type DetailSection } from "./detail-tabs";
import { UnavailableNotes, useEventDetails } from "./event-details";
import { ActivityCard, ActivityWorkContext } from "./activity-card";
import { detail, payload } from "#src/features/session/model/journal.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import {
  toolLabel,
  toolOutput,
  toolState,
  toolFiles,
  fileAction,
  fileMeasure,
  activityFromRecords,
  type ToolActivity,
} from "#src/features/session/model/tool-activity.ts";

export function ToolActivityView({
  source,
  agent,
  seq,
  timeMs,
  loadDetails,
}: {
  source: SnapshotSource<ToolActivity>;
  agent: string;
  seq: bigint;
  timeMs: bigint;
  loadDetails?: LoadEventDetails;
}) {
  const activity = source();
  useLocale();
  const workDialog = useContext(ActivityWorkContext);
  const label = toolLabel(activity, agent);
  const state = toolState(activity, agent);
  const { files, omitted } = toolFiles(activity);
  // A call the provider described says more than its name does: a Skill is
  // "Skill <name> <args>" and its name is only "Skill". A command keeps its
  // name, because the description is about the script rather than instead of
  // it, and stands in only when there is no script to show.
  const heading =
    label.kind === "tool" && label.description ? label.description : label.name;
  const trailing =
    label.command || (label.kind === "command" ? label.description : "");
  const symbol = { pending: "○", working: "•", completed: "✓", failed: "×" }[
    state
  ];
  const status = (
    <span
      className="tool-state"
      role="img"
      aria-label={t(
        state === "completed"
          ? "Completed"
          : state === "failed"
            ? "Failed"
            : state === "working"
              ? "Working"
              : "Pending",
      )}
    >
      {symbol}
    </span>
  );
  const inlineStatus = workDialog ? null : status;
  return (
    <ActivityCard
      seq={seq}
      timeMs={timeMs}
      state={state}
      status={status}
      className="tool-activity"
      title={`${label.name} · ${t("Details")}`}
      details={() => (
        <ToolDetails source={source} seq={seq} loadDetails={loadDetails} />
      )}
    >
      {files.length ? (
        <span className="tool-file-list">
          {files.map((file, index) => (
            <span className="tool-file-row" key={index}>
              {inlineStatus}
              <span className="tool-file-summary">
                {fileAction(file)}{" "}
                <span className="tool-file-path">
                  {file.path || t("(path not reported)")}
                </span>
                {file.movePath && (
                  <>
                    {" "}
                    → <span className="tool-file-path">{file.movePath}</span>
                  </>
                )}
                {fileMeasure(file) && (
                  <span className="tool-file-measure">
                    {" "}
                    · {fileMeasure(file)}
                  </span>
                )}
              </span>
            </span>
          ))}
          {!!omitted && (
            <span className="tool-file-more">
              {t("{count} more files in Details", { count: omitted })}
            </span>
          )}
        </span>
      ) : (
        <>
          {inlineStatus}
          <span className="tool-summary">
            <span>{heading}</span>
            {label.shell && (
              <span className="tool-shell"> · {label.shell}</span>
            )}
            {trailing && <span className="tool-command"> · {trailing}</span>}
          </span>
        </>
      )}
    </ActivityCard>
  );
}

function ToolDetails({
  source,
  seq,
  loadDetails,
}: {
  source: SnapshotSource<ToolActivity>;
  seq: bigint;
  loadDetails?: LoadEventDetails;
}) {
  const original = source();
  useLocale();
  const anchor = original.call ?? original.output[0] ?? original.result!;
  const summary = !!anchor.toolSummary;
  const state = useEventDetails(anchor, summary ? loadDetails : undefined);
  if (summary && state.error) return <ErrorNotice error={state.error} />;
  if (summary && !state.events) return <p className="muted">{t("Loading…")}</p>;
  // The records EventDetails returns are this tool's, so they assemble into
  // this tool's activity -- no searching for which group belongs to the row.
  const activity = summary ? activityFromRecords(state.events!) : original;
  const sections: DetailSection[] = [
    {
      id: "input",
      label: t("Input"),
      value: activity.call
        ? detail(activity.call)
        : t("Input is not available in the loaded history."),
      language: activity.call ? "json" : "plaintext",
    },
    {
      id: "output",
      label: t("Output"),
      value:
        toolOutput(activity) ||
        (activity.result
          ? detail(activity.result)
          : t("No output recorded yet.")),
    },
  ];
  if (activity.result)
    sections.push({
      id: "result",
      label: t("Result"),
      value: detail(activity.result),
      language: "json",
    });
  for (const { request, resolution } of activity.approvals)
    sections.push({
      id: `approval-${request.seq}`,
      label: t("Approval"),
      value: JSON.stringify(
        {
          resolution:
            resolution?.text ?? t("No resolution recorded in loaded history."),
          request: payload(request),
        },
        null,
        2,
      ),
      language: "json",
    });
  return (
    <>
      <UnavailableNotes events={summary ? state.events! : [anchor]} />
      <DetailTabs sections={sections} />
    </>
  );
}
