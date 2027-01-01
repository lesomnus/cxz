import { useEffect, useMemo, useState } from "react";
import type { Session, SessionEvent } from "#gen/cxz/session_pb";
import { sessionInfo } from "./session-info";

// Browsers run a longer timeout at once.
const MAX_TIMEOUT = 2 ** 31 - 1;

/** Calls back once when the clock reaches `at`, also if it did so while the tab slept. */
export function watchReset(at: number, reached: () => void) {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const stop = () => {
    clearTimeout(timer);
    window.removeEventListener("focus", check);
    document.removeEventListener("visibilitychange", check);
  };
  const check = () => {
    clearTimeout(timer);
    const left = at - Date.now();
    if (left > 0) {
      timer = setTimeout(check, Math.min(left, MAX_TIMEOUT));
      return;
    }
    stop();
    reached();
  };
  window.addEventListener("focus", check);
  document.addEventListener("visibilitychange", check);
  check();
  return stop;
}

/** Session information that drops a quota at its reset, without a new event. */
export function useSessionInfo(
  session: Session | undefined,
  events: SessionEvent[],
) {
  const [resets, setResets] = useState(0);
  const info = useMemo(
    () => sessionInfo(session, events),
    [session, events, resets],
  );
  useEffect(() => {
    if (info.nextReset === undefined) return;
    return watchReset(info.nextReset, () => setResets((n) => n + 1));
  }, [info.nextReset]);
  return info;
}
