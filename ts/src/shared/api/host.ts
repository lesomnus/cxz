import { t } from "#src/shared/i18n/i18n.ts";
import type { Connection } from "./connection";
import { gatewayFetch } from "./refusals";

/** What a gateway says about reaching and changing its host's settings. */
export type HostAccess = {
  /** `host_changes` of the gateway's configuration. */
  changes: boolean;
  host: "ready" | "unavailable";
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

/** In-process connections have no host gateway. */
export async function hostAccess(
  c: Connection,
  signal?: AbortSignal,
): Promise<HostAccess | undefined> {
  if (c.inProcess) return undefined;
  const { response, json } = await send(c, "", { signal });
  if (!json && (response.status === 404 || response.ok))
    throw new HostError(
      t("This gateway does not provide host settings."),
      response.status,
    );
  const access = await answer<HostAccess>({ response, json });
  if (
    !access ||
    typeof access.changes !== "boolean" ||
    !["ready", "unavailable"].includes(access.host) ||
    !Array.isArray(access.topics)
  ) {
    throw new HostError(t("Invalid host settings response."), response.status);
  }
  return access;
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
