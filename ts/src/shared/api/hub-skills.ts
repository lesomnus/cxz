import { base64Encode } from "@bufbuild/protobuf/wire";
import { parse } from "yaml";
import { t } from "#src/shared/i18n/i18n.ts";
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
export type SkillFile = { path: string; data: string; executable: boolean };

export class HubSkills {
  constructor(private readonly origin = "") {}

  async list(signal?: AbortSignal): Promise<HubSkillList> {
    return (await this.request("", { signal })).json();
  }
  /** Stores a skill whole. Without `enabled` one that is there stays as it is. */
  put(name: string, files: readonly SkillFile[], enabled?: boolean) {
    return this.send("PUT", name, { files, enabled });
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

/** What a node takes as well (internal/skillconfig). */
export const maxSkillBytes = 2 * 1024 * 1024;
export const maxSkillFiles = 512;

/** What desktops and version control leave in a directory. */
const clutter = /(^|\/)(\.git|\.DS_Store|Thumbs\.db)(\/|$)/;

/**
 * A skill out of a picked directory, or out of files picked by themselves. Its
 * name is what its SKILL.md says. A browser does not tell whether a file is
 * executable, so one that begins with `#!` is taken to be.
 */
export async function readSkill(
  picked: readonly File[],
): Promise<{ name: string; bytes: number; files: SkillFile[] }> {
  const files = picked
    .map((file) => ({
      file,
      // A directory is told with its own name in front.
      path: file.webkitRelativePath
        ? file.webkitRelativePath.split("/").slice(1).join("/")
        : file.name,
    }))
    .filter(({ path }) => !clutter.test(path));
  const skill = files.find(({ path }) => path === "SKILL.md");
  if (!skill) throw new Error(t("There is no SKILL.md in it."));
  const bytes = files.reduce((sum, { file }) => sum + file.size, 0);
  if (bytes > maxSkillBytes || files.length > maxSkillFiles)
    throw new Error(t("A skill holds at most 512 files and 2 MiB."));
  const name = declaredName(await skill.file.text());
  if (!name)
    throw new Error(
      t("Its SKILL.md does not begin with a name and description."),
    );
  return {
    name,
    bytes,
    files: await Promise.all(
      files.map(async ({ file, path }) => {
        const data = new Uint8Array(await file.arrayBuffer());
        return {
          path,
          data: base64Encode(data),
          executable: data[0] === 0x23 && data[1] === 0x21,
        };
      }),
    ),
  };
}

function declaredName(text: string) {
  const [, frontmatter] = /^---\r?\n([\s\S]*?)\r?\n---/.exec(text) ?? [];
  if (!frontmatter) return undefined;
  try {
    const name = parse(frontmatter)?.name;
    return typeof name === "string" && name ? name : undefined;
  } catch {
    return undefined;
  }
}

/** The nodes that are not as the hub has the skill, the ones to decide first. */
export function unsettled(skill: HubSkill) {
  const rank = (status: HubSkillStatus) => (status === "conflict" ? 0 : 1);
  return skill.nodes
    .filter(({ status }) => status !== "synced")
    .sort((a, b) => rank(a.status) - rank(b.status));
}
