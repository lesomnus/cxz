import { memo } from "react";
import {
  eventSource,
  type SnapshotSource,
  type EventSource,
} from "#src/features/session/model/event-source.ts";
import type { LoadEventDetails } from "#src/features/session/model/session-history.ts";
import { Markdown } from "#src/shared/content/markdown.tsx";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";
import { ActivityCard } from "./activity-card";
import { EventDetails } from "./event-details";
import {
  approvalTitle,
  isQuestionEvent,
  questions,
} from "#src/features/session/model/journal.ts";
import { QuestionHistory } from "#src/features/session/questions/question-history.tsx";
import type { ResponseCompletion } from "#src/features/session/model/response-completion.ts";
import type { TurnSummary } from "#src/features/session/model/session-aux.ts";
import { ResponseFooter } from "./response-footer";
import { TurnSummaryView } from "./turn-summary";
import { ResponseHeading } from "./response-heading";
import { InputMessage } from "./input-message";
import type { ToolActivity } from "#src/features/session/model/tool-activity.ts";
import { ToolActivityView } from "./tool-activity-view";
import { isDiagnosticEvent } from "#src/features/session/model/event-diagnostic.ts";
import { DiagnosticCard } from "./diagnostic-card";

// The two ways a turn ends that the transcript has a row of its own for.
function turnEnd(e: { kind: string; text: string }) {
  if (e.kind !== "turn_end") return;
  if (e.text === "interrupted") return t("Turn interrupted");
  if (e.text === "failed") return t("Turn failed");
}

export const EventView = memo(
  function EventView({
    source,
    agent,
    completion,
    summary,
    activitySource,
    loadDetails,
  }: {
    source: EventSource;
    agent: string;
    completion?: ResponseCompletion;
    summary?: TurnSummary;
    activitySource?: SnapshotSource<ToolActivity>;
    loadDetails?: LoadEventDetails;
  }) {
    useLocale();
    const e = source();
    const activity = activitySource?.();
    if (isQuestionEvent(e) && questions(agent, e).length)
      return <QuestionHistory source={eventSource(e)} agent={agent} />;
    if (activity)
      return (
        <ToolActivityView
          source={activitySource!}
          agent={agent}
          seq={e.seq}
          timeMs={e.timeMs}
          loadDetails={loadDetails}
        />
      );
    if (e.kind === "assistant") {
      return (
        <article className="response" data-seq={e.seq.toString()}>
          <ResponseHeading
            agent={agent}
            response={e.response}
            timeMs={e.timeMs}
            text={e.text}
          />
          <Markdown text={e.text} />
          <ResponseFooter completion={completion} />
          {summary && <TurnSummaryView summary={summary} />}
        </article>
      );
    }
    if (e.kind === "input")
      return (
        <article className="input" data-seq={e.seq.toString()}>
          <InputMessage source={eventSource(e)} />
        </article>
      );
    if (isDiagnosticEvent(e))
      return (
        <DiagnosticCard source={eventSource(e)} loadDetails={loadDetails} />
      );
    return (
      <ActivityCard
        seq={e.seq}
        timeMs={e.timeMs}
        title={
          e.kind === "approval" ? approvalTitle(e) : (turnEnd(e) ?? e.kind)
        }
        details={() => (
          <EventDetails
            source={eventSource(e)}
            loadDetails={e.payload.length ? undefined : loadDetails}
          />
        )}
      >
        {e.kind === "approval"
          ? approvalTitle(e)
          : (turnEnd(e) ?? `${e.kind} · ${e.text.slice(0, 160)}`)}
      </ActivityCard>
    );
  },
  (previous, next) =>
    previous.source === next.source &&
    previous.agent === next.agent &&
    previous.activitySource === next.activitySource &&
    previous.loadDetails === next.loadDetails &&
    previous.summary?.text === next.summary?.text &&
    previous.summary?.loading === next.summary?.loading &&
    previous.summary?.failed === next.summary?.failed &&
    JSON.stringify(previous.completion) === JSON.stringify(next.completion),
);
