import { gatewayFetch } from "./refusals.ts";
import type { RoutableConnection } from "./routable-connections.ts";

// The routes a gateway with an `identity` block answers itself; see
// docs/plans/hub.md. They belong to the hub's origin and never to a connection.

export type SignInMethods = { token: boolean; oidc: boolean };

/**
 * How people sign in here. A gateway that does not know the question has only
 * ever had the access token, whatever it answers with.
 */
export async function signInMethods(
  origin: string,
  signal?: AbortSignal,
): Promise<SignInMethods> {
  const tokenOnly = { token: true, oidc: false };
  try {
    const response = await fetch(`${origin}/auth/methods`, {
      cache: "no-store",
      signal,
    });
    if (!response.ok || !isJSON(response)) return tokenOnly;
    const { token, oidc } = await response.json();
    return token === true || oidc === true
      ? { token: token === true, oidc: oidc === true }
      : tokenOnly;
  } catch (error) {
    if (signal?.aborted) throw error;
    return tokenOnly;
  }
}

/**
 * Where signing in with the provider starts. It has to be navigated to: the
 * page's form-action would stop a form at the redirect to the provider.
 */
export function providerSignIn(origin: string, page: string) {
  return `${origin}/auth/oidc/login?return=${encodeURIComponent(page)}`;
}

/** Who is signed in to a hub of several people. */
export type HubUser = {
  id: string;
  email: string;
  name: string;
  admin: boolean;
};

/** The user in an /auth/status answer; a gateway of one owner names nobody. */
export async function hubUser(
  response: Response,
): Promise<HubUser | undefined> {
  if (!isJSON(response)) return undefined;
  const body: unknown = await response.json().catch(() => undefined);
  if (!body || typeof body !== "object") return undefined;
  const { id, email, name, admin } = body as Record<string, unknown>;
  if (typeof id !== "string" || !id) return undefined;
  return {
    id,
    email: typeof email === "string" ? email : "",
    name: typeof name === "string" ? name : "",
    admin: admin === true,
  };
}

export type HubNode = {
  id: string;
  name: string;
  /** Suspended: its owner may not sign in any more, so the hub refuses it. */
  state: "pending" | "attached" | "detached" | "suspended";
  date_created: string;
  date_joined?: string;
  date_last_attached?: string;
  /** Named only when there is no email; the access token's user has neither. */
  owner?: { id: string; email: string; name?: string };
  /** The profile keys of the accounts there that the hub keeps; one's own nodes only. */
  kept_accounts?: string[];
};
export type JoinToken = { join_token: string; expires: string };

/** The rule the hub and the /c/@name path both hold a name to. */
export const connectionName = /^[a-z0-9][a-z0-9-]{0,39}$/;

export class HubError extends Error {
  constructor(
    readonly status: number,
    message: string,
  ) {
    super(message);
  }
}

export class HubNodes {
  constructor(private readonly origin = "") {}

  async list(all: boolean, signal?: AbortSignal): Promise<HubNode[]> {
    const { nodes } = await this.ask<{ nodes: HubNode[] }>(
      all ? "?all=true" : "",
      { signal },
    );
    return nodes;
  }
  create(name: string) {
    return this.ask<HubNode & JoinToken>("", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name }),
    });
  }
  rename(id: string, name: string) {
    return this.ask<HubNode>(`/${encodeURIComponent(id)}`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name }),
    });
  }
  joinToken(id: string) {
    return this.ask<JoinToken>(`/${encodeURIComponent(id)}/join-token`, {
      method: "POST",
    });
  }
  async remove(id: string) {
    await this.request(`/${encodeURIComponent(id)}`, { method: "DELETE" });
  }

  private async ask<T>(path: string, init: RequestInit): Promise<T> {
    return (await this.request(path, init)).json();
  }
  private request(path: string, init: RequestInit) {
    return askHub(`${this.origin}/hub/nodes${path}`, init);
  }
}

/** The hub lists an app key's grants but never its secret. */
export type AccessToken = {
  id: string;
  name: string;
  date_created: string;
  date_expires?: string;
  date_last_used?: string;
  allow?: string[];
  scope?: string;
};

export type TokenRequest = {
  name: string;
  allow: string[];
  scope: string;
  date_expired?: string;
};

export type TokenApproval = {
  handle: string;
  user_code: string;
  verification_uri: string;
  verification_uri_complete?: string;
  expires_in: number;
  interval: number;
};

export const tokenExpired = (token: AccessToken, now = Date.now()) =>
  !!token.date_expires && Date.parse(token.date_expires) <= now;

/** Only the account page receives the code. The poll handle stays in the hub. */
export function approvalLink(approval: TokenApproval) {
  const base = new URL(approval.verification_uri);
  const target = new URL(approval.verification_uri_complete || base.href);
  if (
    target.origin !== base.origin ||
    target.username ||
    target.password ||
    (target.protocol !== "https:" &&
      !(
        target.protocol === "http:" &&
        ["localhost", "127.0.0.1", "[::1]"].includes(target.hostname)
      ))
  )
    throw new Error("Invalid account verification URL");
  return target.href;
}

export class HubTokens {
  constructor(private readonly origin = "") {}

  /** A local installation without roster has no app keys. */
  async list(signal?: AbortSignal): Promise<AccessToken[] | null> {
    try {
      const response = await askHub(`${this.origin}/hub/tokens`, { signal });
      return (await response.json()).tokens;
    } catch (error) {
      if (error instanceof HubError && error.status === 404) return null;
      throw error;
    }
  }
  async begin(
    request: TokenRequest,
    signal: AbortSignal,
  ): Promise<TokenApproval> {
    const response = await askHub(`${this.origin}/hub/tokens/begin`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(request),
      signal,
    });
    const approval: TokenApproval = await response.json();
    if (
      !approval.handle ||
      !approval.user_code ||
      !(approval.expires_in > 0) ||
      !Number.isFinite(approval.interval)
    )
      throw new Error("Invalid token approval");
    approvalLink(approval);
    return approval;
  }

  /** Poll only after the requested interval, including after a pending answer.
   * Each slow_down permanently adds five seconds (RFC 8628, section 3.5). */
  async wait(
    approval: TokenApproval,
    signal: AbortSignal,
  ): Promise<{ token: string } | { error: "access_denied" | "expired_token" }> {
    let interval = Math.max(1, approval.interval) * 1000;
    const end = Date.now() + approval.expires_in * 1000;
    while (Date.now() < end) {
      await pause(Math.min(interval, end - Date.now()), signal);
      if (Date.now() >= end) break;
      const response = await gatewayFetch(`${this.origin}/hub/tokens/poll`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ handle: approval.handle }),
        cache: "no-store",
        signal,
      });
      if (response.status === 400 && isJSON(response)) {
        const { error, error_description } = await response.json();
        if (error === "authorization_pending") continue;
        if (error === "slow_down") {
          interval += 5000;
          continue;
        }
        if (error === "access_denied" || error === "expired_token")
          return { error };
        throw new HubError(
          400,
          error_description || error || "Token request refused",
        );
      }
      if (!response.ok) throw await hubError(response);
      const { token } = await response.json();
      if (typeof token !== "string" || !token) throw new Error("Missing token");
      return { token };
    }
    return { error: "expired_token" };
  }
  async revoke(id: string) {
    await askHub(`${this.origin}/hub/tokens/${encodeURIComponent(id)}`, {
      method: "DELETE",
    });
  }
}

function pause(ms: number, signal: AbortSignal) {
  return new Promise<void>((resolve, reject) => {
    signal.throwIfAborted();
    const timer = setTimeout(() => {
      signal.removeEventListener("abort", stop);
      resolve();
    }, ms);
    function stop() {
      clearTimeout(timer);
      reject(signal.reason);
    }
    signal.addEventListener("abort", stop, { once: true });
  });
}

/** Read the key on stdin to keep it out of shell history. */
export const loginCommand = (origin: string) =>
  `cxz hub login --token-file - ${origin}`;

async function hubError(response: Response) {
  return new HubError(
    response.status,
    (await response.text()).trim() || `HTTP ${response.status}`,
  );
}

/** A request to one of the hub's own routes; what it refuses is a HubError. */
export async function askHub(url: string, init: RequestInit) {
  const response = await gatewayFetch(url, { cache: "no-store", ...init });
  if (!response.ok) throw await hubError(response);
  return response;
}

/** What to run on the machine, in order. Flags go before the hub's origin. */
export function joinCommands(token: string, origin: string) {
  return [`cxz web join --token ${token} ${origin}`, "cxz web up"];
}

const attachedTo = "attach://";

/** Whether a connection is a gateway attached to this one, as a hub's nodes are. */
export const isAttached = ({ id, entry }: RoutableConnection) =>
  !!id && entry?.target === attachedTo + id;

/**
 * Whether the connection list no longer says what the nodes do: a node joined
 * since, or one was renamed or removed. A node that never joined is not a connection.
 */
export function listIsBehind(
  own: readonly HubNode[],
  connections: readonly RoutableConnection[],
) {
  const joined = own.filter((node) => node.state !== "pending");
  const ids = new Set(joined.map((node) => node.id));
  const listed = new Map(
    connections
      .filter(isAttached)
      .map(({ id, alias }): [string, string] => [id!, alias]),
  );
  return (
    joined.some((node) => listed.get(node.id) !== node.name) ||
    [...listed.keys()].some((id) => !ids.has(id))
  );
}

function isJSON(response: Response) {
  return !!response.headers.get("content-type")?.includes("application/json");
}
