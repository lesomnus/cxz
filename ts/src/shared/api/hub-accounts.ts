import { askHub, HubError } from "./hub.ts";

// The accounts a hub of several people keeps for each of them and brings to
// their nodes; see docs/plans/hub.md. No login is among it.

export type HubAccountStatus =
  | "synced"
  | "retired"
  | "excluded"
  | "pending"
  | "conflict"
  | "kept"
  | "failed"
  | "needs_update"
  | "detached";

/** What describes an account, at the hub or on a node. */
export type AccountText = {
  alias: string;
  name: string;
  description: string;
};
export type HeldAccount = AccountText & {
  agent: string;
  auth_backend: string;
  retired?: boolean;
  /** Bound to one provider account, by the first login. */
  pinned: boolean;
};
export type AccountAtNode = {
  node: string;
  status: HubAccountStatus;
  error?: string;
  /** Its owner said not to use it there, whatever became of that so far. */
  excluded?: boolean;
  /** What a conflict is about. */
  reason?: "changed" | "alias" | "kind";
  /** What the node has instead. */
  held?: HeldAccount;
  login?: "ready" | "login_required" | "session_scoped" | "busy";
};
export type HubAccount = AccountText & {
  /** What the account is on every node, and never changes. */
  key: string;
  agent: string;
  auth_backend: string;
  pinned: boolean;
  date_updated: string;
  /** Removed here; the nodes listed have it retired, or are to. */
  erased?: boolean;
  nodes: AccountAtNode[];
};
export type LocalAccount = HeldAccount & { key: string };
export type AccountHost = {
  id: string;
  name: string;
  attached: boolean;
  needs_update?: boolean;
  error?: string;
  /** What only this node has. */
  local: LocalAccount[];
};
export type HubAccountList = { accounts: HubAccount[]; nodes: AccountHost[] };

/** What nodes take for an alias (internal/accounts). */
export const accountAlias = /^[a-z][a-z0-9-]{0,62}$/;

export class HubAccounts {
  constructor(private readonly origin = "") {}

  /** Null from a hub of an earlier version, which keeps no accounts. */
  async list(signal?: AbortSignal): Promise<HubAccountList | null> {
    try {
      return await (await this.request("", { signal })).json();
    } catch (error) {
      if (error instanceof HubError && error.status === 404) return null;
      throw error;
    }
  }
  /** Without a backend the hub takes the default of the agent. */
  add(agent: string, text: AccountText, auth_backend?: string) {
    return this.send("POST", "", { agent, ...text, auth_backend });
  }
  /** `unpin` lets the next login say which provider account it is. */
  edit(key: string, change: Partial<AccountText> & { unpin?: true }) {
    return this.send("PATCH", at(key), change);
  }
  /** Out of use on every node. Nothing is erased, and it can be restored. */
  async remove(key: string) {
    await this.request(at(key), { method: "DELETE" });
  }
  async restore(key: string) {
    await this.request(`${at(key)}/restore`, { method: "POST" });
  }
  /** Whose version stays at a node where the two differ. */
  resolve(key: string, node: string, use: "hub" | "node") {
    return this.send("POST", `${at(key)}/resolve`, { node, use });
  }
  exclude(key: string, node: string, excluded: boolean) {
    return this.send("POST", `${at(key)}/exclude`, { node, excluded });
  }
  /** Keeps at the hub what so far only this node has. */
  adopt(key: string, node: string) {
    return this.send("POST", `${at(key)}/adopt`, { node });
  }

  private async send(method: string, path: string, body: object) {
    await this.request(path, {
      method,
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  }
  private request(path: string, init: RequestInit) {
    return askHub(`${this.origin}/hub/accounts${path}`, init);
  }
}

const at = (key: string) => `/${encodeURIComponent(key)}`;
