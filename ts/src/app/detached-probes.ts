const FIRST_MS = 2_000;
const LONGEST_MS = 15_000;

/** The hub's Retry-After is where the wait starts; it doubles from there. */
export function probeDelay(attempt: number, retryAfter?: string | null) {
  const hint = Number(retryAfter) * 1000;
  const first = Number.isFinite(hint) && hint > 0 ? hint : FIRST_MS;
  return Math.min(LONGEST_MS, first * 2 ** Math.min(attempt, 10));
}

/**
 * Asks again about connections whose gateway is not attached. A probe that
 * comes due in a hidden tab is held until resume() finds the tab visible.
 */
export class DetachedProbes {
  private readonly waiting = new Map<
    string,
    { attempt: number; due: boolean; timer: ReturnType<typeof setTimeout> }
  >();

  constructor(
    private readonly probe: (handle: string) => void,
    private readonly visible = () => document.visibilityState === "visible",
  ) {}

  /** The connection was just found detached: ask again, later each time. */
  wait(handle: string, retryAfter?: string | null) {
    const previous = this.waiting.get(handle);
    clearTimeout(previous?.timer);
    const attempt = previous ? previous.attempt + 1 : 0;
    const entry = {
      attempt,
      due: false,
      timer: setTimeout(
        () => {
          entry.due = true;
          this.ask(handle);
        },
        probeDelay(attempt, retryAfter),
      ),
    };
    this.waiting.set(handle, entry);
  }

  /** The connection is no longer detached, whatever it is instead. */
  stop(handle: string) {
    clearTimeout(this.waiting.get(handle)?.timer);
    this.waiting.delete(handle);
  }

  resume() {
    for (const handle of this.waiting.keys()) this.ask(handle);
  }

  dispose() {
    for (const handle of [...this.waiting.keys()]) this.stop(handle);
  }

  private ask(handle: string) {
    const entry = this.waiting.get(handle);
    if (!entry?.due || !this.visible()) return;
    entry.due = false;
    this.probe(handle);
  }
}
