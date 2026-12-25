import type { Skill, SkillActivation } from "#gen/cxz/skill_pb";
import type { HubSkillStatus } from "#src/shared/api/hub-skills.ts";
import type { ProjectActivation } from "#src/features/settings/components/project-activations.tsx";
import { projectId } from "#src/shared/api/project-id.ts";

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
