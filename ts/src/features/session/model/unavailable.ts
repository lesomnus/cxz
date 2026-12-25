import type { SessionEvent } from "#gen/cxz/session_pb";
import { t } from "#src/shared/i18n/i18n.ts";

function size(bytes: bigint) {
  const n = Number(bytes);
  if (n < 1024) return `${n} B`;
  if (n < 1048576) return `${(n / 1024).toFixed(1)} KiB`;
  return `${(n / 1048576).toFixed(1)} MiB`;
}

/**
 * What these records held and no longer do, one sentence each. A record that
 * lost its content looks like one that never had any, so the reader is told.
 */
export function unavailableNotes(events: readonly SessionEvent[]): string[] {
  const notes = new Set<string>();
  for (const event of events)
    for (const part of event.unavailable) {
      const what =
        part.field + (part.bytes > 0n ? ` (${size(part.bytes)})` : "");
      const when = part.atMs > 0n ? new Date(Number(part.atMs)) : undefined;
      if (part.state === "not_recorded")
        notes.add(
          t("Not recorded: {what}. The history policy has it off.", { what }),
        );
      else if (part.state === "volatile_lost")
        notes.add(
          t("Kept in memory only and lost at a restart: {what}.", { what }),
        );
      else
        notes.add(
          when
            ? t("Removed by the history storage limit on {when}: {what}.", {
                what,
                when: when.toLocaleString(),
              })
            : t("Removed by the history storage limit: {what}.", { what }),
        );
    }
  return [...notes];
}
