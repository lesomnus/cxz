import { ErrorNotice } from "#src/shared/errors/error-notice.tsx";
import type { EventSource } from "#src/features/session/model/event-source.ts";
import { useEffect, useState } from "react";
import type { SessionEvent } from "#gen/cxz/session_pb";
import type { LoadEventDetails } from "#src/features/session/model/session-history.ts";
import { DetailTabs, type DetailSection } from "./detail-tabs";
import { unavailableNotes } from "#src/features/session/model/unavailable.ts";
import { detail } from "#src/features/session/model/journal.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import { useLocale } from "#src/shared/i18n/i18n-react.tsx";

// Mounting a preview triggers the read. Closing/replacing it cancels the request;
// native tool output never occupies the main transcript's historical cache.
export function useEventDetails(event: SessionEvent, load?: LoadEventDetails) {
  const [state, setState] = useState<{
    events?: SessionEvent[];
    error?: string;
  }>({});
  useEffect(() => {
    if (!load) return;
    const controller = new AbortController();
    setState({});
    void load(event.seq, controller.signal)
      .then((events) => {
        if (!controller.signal.aborted) setState({ events });
      })
      .catch((error) => {
        if (!controller.signal.aborted) setState({ error: String(error) });
      });
    return () => controller.abort();
  }, [event.seq, load]);
  return !load ? { events: [event] } : state;
}
// Above the details rather than in place of them: a record can lose its output
// and still hold what was asked for.
export function UnavailableNotes({ events }: { events: SessionEvent[] }) {
  return unavailableNotes(events).map((note) => (
    <p className="muted" role="note" key={note}>
      {note}
    </p>
  ));
}
export function EventDetails({
  source,
  loadDetails,
}: {
  source: EventSource;
  loadDetails?: LoadEventDetails;
}) {
  const event = source();
  useLocale();
  const state = useEventDetails(event, loadDetails);
  if (state.error) return <ErrorNotice error={state.error} />;
  if (!state.events) return <p className="muted">{t("Loading…")}</p>;
  const sections: DetailSection[] = [];
  for (const e of state.events) {
    if (e.text)
      sections.push({
        id: `output-${e.seq}`,
        label: t("Output"),
        value: e.text,
      });
    if (e.payload.length)
      sections.push({
        id: `result-${e.seq}`,
        label: t("Result"),
        value: detail(e),
        language: "json",
      });
  }
  return (
    <>
      <UnavailableNotes events={state.events} />
      <DetailTabs sections={sections} />
    </>
  );
}
