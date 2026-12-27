import type { MessageInitShape } from "@bufbuild/protobuf";
import type {
  Skill,
  SkillActivation,
  SkillSourceSchema,
} from "#gen/cxz/skill_pb";
import type { HubSkillStatus } from "#src/shared/api/hub-skills.ts";
import type { ProjectActivation } from "#src/features/settings/components/project-activations.tsx";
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

/** An archive as a Manager is asked about it. */
export const sourceOf = (
  archive: SkillArchive,
  digest = "",
): MessageInitShape<typeof SkillSourceSchema> => ({
  body:
    "url" in archive
      ? { case: "ref", value: { url: archive.url, digest } }
      : { case: "embedded", value: archive.data },
});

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
