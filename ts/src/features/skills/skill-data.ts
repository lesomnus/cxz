import type { MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import type {
  Skill,
  SkillActivation,
  SkillSourceSchema,
} from "#gen/cxz/skill_pb";
import type { HubSkillStatus } from "#src/shared/api/hub-skills.ts";
import type { ProjectActivation } from "#src/features/settings/components/project-activations.tsx";
import type { Connection } from "#src/shared/api/connection.ts";
import { uploadSkill, withArchive } from "#src/shared/api/skill-upload.ts";
import { projectId } from "#src/shared/api/project-id.ts";
import type { SkillArchive } from "#src/shared/content/skill-files.ts";

/** A skill's name is its own and does not change. */
export const skillRef = (name: string) => ({
  key: { case: "name" as const, value: name },
});

/** The decision a project made itself. One of its sessions' is not it. */
export const decisionOf = (
  activations: readonly SkillActivation[],
  skill: string,
  project: string,
) =>
  activations.find(
    (item) =>
      item.skill?.name === skill &&
      !!item.project &&
      projectId(item.project) === project,
  );

export const projectSkills = (
  skills: readonly Skill[],
  activations: readonly SkillActivation[],
  project: string,
): ProjectActivation[] =>
  skills.map((skill) => ({
    id: skill.name,
    name: skill.name,
    detail: skill.desc,
    inherited: skill.enabled,
    decision: decisionOf(activations, skill.name, project)?.enabled,
  }));

/**
 * Whether a change made on the node would be undone by the hub. One that was
 * edited on the node is its owner's to settle, and is left alone until then.
 */
export const isHeld = (status?: HubSkillStatus) =>
  !!status && status !== "conflict" && status !== "kept";

type Source = MessageInitShape<typeof SkillSourceSchema>;

/** Asks a Manager about an archive, or has it stored. */
export function withSource<T>(
  c: Connection,
  archive: SkillArchive,
  digest: string | undefined,
  ask: (source: Source) => Promise<T>,
): Promise<T> {
  if ("url" in archive)
    return ask({
      body: { case: "ref", value: { url: archive.url, digest: digest ?? "" } },
    });
  return withArchive(
    c,
    archive.data,
    (archive) => uploadSkill(c, archive),
    (sent) =>
      ask({
        body:
          "data" in sent
            ? { case: "embedded", value: sent.data }
            : { case: "ref", value: sent },
      }),
    (error) => ConnectError.from(error).code === Code.FailedPrecondition,
  );
}

/** The archive a skill came in, unless it was edited since. */
export const originOf = (skill: Skill) =>
  skill.source?.body.case === "ref" ? skill.source.body.value : undefined;

/** Hands a skill to the browser to keep. */
export function saveSkill(name: string, zip: Blob) {
  const url = URL.createObjectURL(zip);
  const link = document.createElement("a");
  link.href = url;
  link.download = `${name}.zip`;
  document.body.append(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}
