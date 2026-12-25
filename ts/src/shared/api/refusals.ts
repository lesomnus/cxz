/**
 * A gateway's own refusal of a request: 401 is the browser's session being
 * gone, 403 and 404 below `/c/` are a connection that is not this person's, or
 * not there any more.
 */
export type Refusal = { status: 401 | 403 | 404; url: string };

const listeners = new Set<(refusal: Refusal) => void>();

export function onRefusal(listener: (refusal: Refusal) => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

/**
 * Passes on an answer that may be about the session or the connection rather
 * than about what was asked. One refusal settles nothing: who listens asks the
 * gateway before believing it. The Manager's own refusals are Connect errors,
 * which are JSON, and a gateway's are text.
 */
export function noteRefusal(
  url: string,
  { status, headers }: Pick<Response, "status" | "headers">,
) {
  if (status !== 401 && status !== 403 && status !== 404) return;
  if (/\bjson\b/.test(headers.get("content-type") ?? "")) return;
  for (const listener of [...listeners]) listener({ status, url });
}

/** `fetch` for anything a gateway answers to somebody signed in. */
export const gatewayFetch: typeof fetch = async (input, init) => {
  const response = await fetch(input, init);
  noteRefusal(input instanceof Request ? input.url : String(input), response);
  return response;
};

/** The connection a refused request was for; the hub's own routes have none. */
export function refusedConnection<T extends { baseUrl: string }>(
  connections: readonly T[],
  url: string,
): T | undefined {
  return connections.find(
    ({ baseUrl }) =>
      baseUrl.includes("/c/") &&
      url.startsWith(`${baseUrl.replace(/\/$/, "")}/`),
  );
}

/**
 * Lets one question about the same thing be asked at a time, and none for a
 * while after an answer that contradicted the refusal, so that a call which is
 * always refused does not become a poll.
 */
export class RefusalChecks {
  private busy = new Set<string>();
  private quietUntil = new Map<string, number>();
  constructor(
    private quietMs = 15_000,
    private now: () => number = Date.now,
  ) {}
  /** `ask` says whether the refusal turned out to be about nothing. */
  async run(about: string, ask: () => Promise<boolean>) {
    if (this.busy.has(about) || this.now() < (this.quietUntil.get(about) ?? 0))
      return;
    this.busy.add(about);
    try {
      if (await ask()) this.quietUntil.set(about, this.now() + this.quietMs);
    } catch {
      // Not answered, so nothing is known. The next refusal asks again.
    } finally {
      this.busy.delete(about);
    }
  }
}
