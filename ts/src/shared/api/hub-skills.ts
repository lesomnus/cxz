import { fromJson } from "@bufbuild/protobuf";
import { base64Encode } from "@bufbuild/protobuf/wire";
import {
  type SkillInspection,
  SkillInspectionSchema,
} from "#gen/cxz/skill_svc_pb";
import type { SkillFile } from "#src/shared/content/skill-files.ts";
import { askHub } from "./hub.ts";

// The skills a hub of several people keeps for each of them and brings to their
// nodes; see docs/plans/hub.md.

export type HubSkillStatus =
  | "synced"
  | "pending"
  | "conflict"
  | "kept"
  | "failed"
  | "needs_update"
  | "detached";

export type HubSkill = {
  name: string;
  description: string;
  digest: string;
  enabled: boolean;
  date_updated: string;
  /** Removed here, and still at the nodes listed. */
  erased?: boolean;
  nodes: { node: string; status: HubSkillStatus; error?: string }[];
};
export type LocalSkill = {
  name: string;
  description: string;
  enabled: boolean;
};
export type SkillHost = {
  id: string;
  name: string;
  attached: boolean;
  needs_update?: boolean;
  error?: string;
  /** What only this node has. */
  local: LocalSkill[];
};
export type HubSkillList = { skills: HubSkill[]; nodes: SkillHost[] };

export class HubSkills {
  constructor(private readonly origin = "") {}

  async list(signal?: AbortSignal): Promise<HubSkillList> {
    return (await this.request("", { signal })).json();
  }
  /** Stores a skill whole. Without `enabled` one that is there stays as it is. */
  put(name: string, files: readonly SkillFile[], enabled?: boolean) {
    return this.send("PUT", name, {
      files: files.map((file) => ({ ...file, data: base64Encode(file.data) })),
      enabled,
    });
  }
  /** Stores what an archive has, as [put] does with files. */
  putArchive(name: string, data: Uint8Array, path: string, enabled?: boolean) {
    return this.send("PUT", name, {
      archive: base64Encode(data),
      path,
      enabled,
    });
  }
  /** What an archive has. A hub does not fetch one from a URL. */
  async inspect(data: Uint8Array, path?: string): Promise<SkillInspection> {
    const response = await askHub(`${this.origin}/hub/skill-archives`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ archive: base64Encode(data), path }),
    });
    return fromJson(SkillInspectionSchema, await response.json(), {
      ignoreUnknownFields: true,
    });
  }
  /** The skill as a zip. */
  async archive(name: string): Promise<Blob> {
    return (await this.request(`${at(name)}/archive`, {})).blob();
  }
  enable(name: string, enabled: boolean) {
    return this.send("PATCH", name, { enabled });
  }
  async remove(name: string) {
    await this.request(at(name), { method: "DELETE" });
  }
  /** Whose version stays at a node where the two differ. */
  resolve(name: string, node: string, use: "hub" | "node") {
    return this.send("POST", name, { node, use }, "/resolve");
  }
  /** Keeps at the hub what so far only this node has. */
  adopt(name: string, node: string) {
    return this.send("POST", name, { node }, "/adopt");
  }

  private async send(method: string, name: string, body: object, action = "") {
    await this.request(at(name) + action, {
      method,
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  }
  private request(path: string, init: RequestInit) {
    return askHub(`${this.origin}/hub/skills${path}`, init);
  }
}

const at = (name: string) => `/${encodeURIComponent(name)}`;

/** The nodes that are not as the hub has the skill, the ones to decide first. */
export function unsettled(skill: HubSkill) {
  const rank = (status: HubSkillStatus) => (status === "conflict" ? 0 : 1);
  return skill.nodes
    .filter(({ status }) => status !== "synced")
    .sort((a, b) => rank(a.status) - rank(b.status));
}
