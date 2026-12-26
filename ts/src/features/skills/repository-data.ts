import type {
  RepositoryContents,
  RepositoryContents_Item,
  RepositoryInstructionsPolicy,
} from "#gen/cxz/installation_pb";
import type { Project } from "#gen/cxz/project_pb";
import { projectId } from "#src/shared/api/project-id.ts";
import { t } from "#src/shared/i18n/i18n.ts";

/** What a project decided for itself, if it did. */
export const repositoryDecision = (
  policy: Pick<RepositoryInstructionsPolicy, "projects">,
  project?: Pick<Project, "id">,
) =>
  project &&
  policy.projects.find(
    (item) => projectId({ id: item.project }) === projectId(project),
  )?.enabled;

type Item = Pick<
  RepositoryContents_Item,
  "kind" | "path" | "description" | "shadowedBy" | "note" | "delivered"
>;

const kindOf = (kind: string) =>
  ({
    instructions: t("Instructions"),
    skill: t("Skill"),
    command: t("Command"),
    agent: t("Agent"),
  })[kind] ?? kind;

const shadowOf = (by: string) =>
  ({
    library: t("a skill in the library has the name"),
    mapped: t("a mapped file has the name"),
    repository: t("another one in the repository has the name"),
  })[by] ?? by;

const noteOf = (note: string) =>
  ({
    outside: t("it leads outside the workspace"),
    large: t("over the size or number limit"),
    cut: t("only its beginning, being too long"),
    name: t("its name cannot be used"),
    partial: t("without some of its files"),
    unusable: t("it cannot be read"),
  })[note] ?? note;

export const repositoryItemDetail = (item: Item) =>
  [
    kindOf(item.kind),
    item.shadowedBy
      ? shadowOf(item.shadowedBy)
      : item.note && noteOf(item.note),
    item.path,
    item.description,
  ]
    .filter(Boolean)
    .join(" · ");

export const repositoryItemState = (item: Item) =>
  item.delivered ? t("Yes") : item.shadowedBy ? t("Shadowed") : t("No");

/** What there is to say when nothing is listed. */
export function repositoryStateNote({
  state,
  items,
}: Pick<RepositoryContents, "state"> & { items: readonly unknown[] }) {
  switch (state) {
    case "on":
      return items.length
        ? undefined
        : t("This project's repository has nothing for Claude.");
    case "off":
      return undefined;
    default:
      return t(
        "The repository can be listed while the project runs, with a runtime that is up to date.",
      );
  }
}
