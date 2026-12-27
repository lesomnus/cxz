import type { Connection } from "./connection";
import { gatewayFetch } from "./refusals";

/** What a gateway says about reaching and changing its host's settings. */
export type HostAccess = {
  /** `host_changes` of the gateway's configuration. */
  changes: boolean;
  /** Outdated is a host helper from before these settings. */
  host: "ready" | "unavailable" | "outdated";
  /** What this version of the host has. */
  topics: string[];
  /** Topics that are only read here, because this connection is a hub's. */
  fixed?: string[];
};

export class HostError extends Error {
  constructor(
    message: string,
    readonly status: number,
    /** What a person has to agree to before asking again. */
    readonly findings?: string[],
  ) {
    super(message);
  }
}

async function send(c: Connection, path: string, init?: RequestInit) {
  const response = await gatewayFetch(
    `${c.baseUrl.replace(/\/$/, "")}/host/${path}`,
    { cache: "no-store", ...init },
  );
  const json = /\bjson\b/.test(response.headers.get("content-type") ?? "");
  return { response, json };
}

/**
 * Undefined is a connection whose gateway has no such settings: an older one,
 * or the sandbox, which has no gateway.
 */
export async function hostAccess(
  c: Connection,
  signal?: AbortSignal,
): Promise<HostAccess | undefined> {
  if (c.inProcess) return undefined;
  const { response, json } = await send(c, "", { signal });
  if (response.ok && json) return response.json();
  // An older gateway answers with a page or that there is none.
  if (response.ok || response.status === 404) return undefined;
  throw new HostError((await response.text()).trim(), response.status);
}

export async function readHost<T>(
  c: Connection,
  path: string,
  signal?: AbortSignal,
): Promise<T> {
  return answer(await send(c, path, { signal }));
}

/** Makes a change and returns what the topic is after it. */
export async function changeHost<T>(
  c: Connection,
  path: string,
  body: unknown,
  method: "PUT" | "POST" | "DELETE" = "PUT",
): Promise<T> {
  return answer(
    await send(c, path, {
      method,
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    }),
  );
}

async function answer<T>({
  response,
  json,
}: Awaited<ReturnType<typeof send>>): Promise<T> {
  if (response.ok && json) return response.json();
  const refusal: { message?: string; findings?: string[] } = json
    ? await response.json()
    : { message: (await response.text()).trim() };
  throw new HostError(
    refusal.message || `HTTP ${response.status}`,
    response.status,
    refusal.findings,
  );
}
