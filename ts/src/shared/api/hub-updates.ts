import { askHub, HubError } from "./hub.ts";

// Updating a hub's nodes from the hub; see docs/updates.md. The hub only says to
// which version, and each node decides whether it takes that.

export type UpdateVersion = { version?: string; revision?: string };

/** What a node last said of itself. */
export type NodeUpdateStatus = {
  running: UpdateVersion;
  channel?: string;
  mode: string;
  /** Why it takes no update from this hub now, as a code; absent when it does. */
  refuses?: string;
  pin?: string;
  available?: UpdateVersion;
  date_checked?: string;
  outdated?: { revision: string; projects: number }[];
};

export type UpdateState =
  | "pending"
  | "waiting"
  | "applying"
  | "succeeded"
  | "failed"
  | "refused"
  | "skipped"
  | "cancelled"
  | "expired";

export type NodeUpdateRequest = {
  id: string;
  /** The sequence it is a part of. */
  batch?: string;
  state: UpdateState;
  target: string;
  from?: string;
  to?: string;
  turns?: number;
  code?: string;
  reason?: string;
  date_created: string;
  date_expires: string;
  date_updated: string;
  date_finished?: string;
  cancelling?: boolean;
};

export type NodeUpdate = {
  id: string;
  name: string;
  state: "pending" | "attached" | "detached" | "suspended";
  owner?: { id: string; email: string; name?: string };
  /** Absent until the node was attached to a hub that asks. */
  status?: NodeUpdateStatus;
  date_seen?: string;
  update?: NodeUpdateRequest;
};

export type LeftOut = { id: string; name: string; code: string };
export type StartedUpdates = {
  updates: NodeUpdateRequest[];
  left_out: LeftOut[];
};

/** A refusal with a code, for a reason in the person's own language. */
export class UpdateRefused extends HubError {
  constructor(
    status: number,
    message: string,
    readonly code: string,
  ) {
    super(status, message);
  }
}

export class HubUpdates {
  constructor(private readonly origin = "") {}

  /** Null from a hub of an earlier version, which updates no nodes. */
  async list(all: boolean, signal?: AbortSignal): Promise<NodeUpdate[] | null> {
    try {
      const response = await askHub(this.url(all ? "?all=true" : ""), {
        signal,
      });
      return (await response.json()).nodes;
    } catch (error) {
      if (error instanceof HubError && error.status === 404) return null;
      throw error;
    }
  }
  start(node: string) {
    return this.ask({ node });
  }
  /** One node after another until one fails: one's own, or everybody's. */
  startAll(everybody: boolean) {
    return this.ask(everybody ? { all: true, everybody } : { all: true });
  }
  async cancel(id: string) {
    await this.send(`/${encodeURIComponent(id)}`, { method: "DELETE" });
  }
  async cancelSequence(id: string) {
    await this.send(`/sequence/${encodeURIComponent(id)}`, {
      method: "DELETE",
    });
  }

  private url(path: string) {
    return `${this.origin}/hub/updates${path}`;
  }
  private async ask(body: object): Promise<StartedUpdates> {
    const response = await this.send("", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
    return response.json();
  }
  private async send(path: string, init: RequestInit) {
    try {
      return await askHub(this.url(path), init);
    } catch (error) {
      if (error instanceof HubError) throw refusal(error);
      throw error;
    }
  }
}

function refusal(error: HubError) {
  try {
    const { code, reason } = JSON.parse(error.message);
    if (typeof code === "string" && typeof reason === "string")
      return new UpdateRefused(error.status, reason, code);
  } catch {
    // Not one of these; it says what it says.
  }
  return error;
}

export const versionName = ({ version, revision }: UpdateVersion) =>
  version || (revision ? `source-${revision.slice(0, 12)}` : "");

/** Whether a request can still come to something. */
export const updateOpen = (update?: NodeUpdateRequest) =>
  !!update && !update.date_finished;

/** Whether the person can start an update of this node now. */
export const canUpdate = (node: NodeUpdate) =>
  node.state !== "pending" &&
  node.state !== "suspended" &&
  !!node.status &&
  !node.status.refuses &&
  !updateOpen(node.update);
