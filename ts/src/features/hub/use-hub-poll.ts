import { useEffect, useRef, useState } from "react";

/**
 * The hub does not say when something changes, so it is asked while somebody is
 * looking. `ask` has to keep its identity for as long as it asks the same.
 */
export function useHubPoll<T>(
  ask: (signal: AbortSignal) => Promise<T>,
  every: number,
  failed: (error: unknown) => void,
) {
  const [value, setValue] = useState<T>();
  const [error, setError] = useState("");
  const [asked, setAsked] = useState(0);
  const onFailure = useRef(failed);
  onFailure.current = failed;
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let busy = false;
    async function next() {
      clearTimeout(timer);
      if (busy || document.visibilityState !== "visible") return;
      busy = true;
      try {
        const value = await ask(signal);
        if (signal.aborted) return;
        setValue(value);
        setError("");
      } catch (error) {
        if (signal.aborted) return;
        setError(error instanceof Error ? error.message : String(error));
        onFailure.current(error);
      } finally {
        busy = false;
        if (!signal.aborted) timer = setTimeout(next, every);
      }
    }
    void next();
    document.addEventListener("visibilitychange", next);
    return () => {
      controller.abort();
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", next);
    };
  }, [ask, every, asked]);
  return { value, error, reload: () => setAsked((n) => n + 1) };
}
