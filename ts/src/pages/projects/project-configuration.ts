import type { RenderDevcontainerReply } from "#gen/cxz/installation_pb";
import type { Project } from "#gen/cxz/project_pb";
import type { ProjectPathEntry } from "#gen/cxz/project_svc_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import { errorNotificationOptions } from "#src/shared/errors/error-notification.ts";
import { t } from "#src/shared/i18n/i18n.ts";

/** The merge as Compose resolves it; see internal/devcontainerrender. */
export const resolvedCompose = "compose/resolved.yaml";

// How internal/workspace/devcontainer_render.go begins each file it left out.
const omitted = "Not shown: ";

const folder = ".devcontainer";
const file = "devcontainer.json";
const maxFolders = 64;

async function entries(
  c: Pick<Connection, "projects">,
  project: Project,
  path: string,
  signal: AbortSignal,
) {
  const found: ProjectPathEntry[] = [];
  for await (const reply of c.projects.paths(
    { ref: { key: { case: "id", value: project.id } }, path },
    // The caller says what could not be listed; typing a path still works.
    { signal, ...errorNotificationOptions(false) },
  ))
    found.push(...reply.entries);
  return found;
}

/**
 * The devcontainer files of a project, relative to its workspace and in the
 * order internal/workspace's Discover looks for them. They are listed through
 * the project's container, so it has to be running.
 */
export async function configurationFiles(
  c: Pick<Connection, "projects">,
  project: Project,
  signal: AbortSignal,
) {
  const root = project.status?.remoteWorkspace.replace(/\/+$/, "");
  if (!root) return [];
  const list = (path: string) => entries(c, project, path, signal);
  const top = await list(`${root}/`);
  const files: string[] = [];
  const nested: string[] = [];
  if (top.some((entry) => entry.directory && entry.name === folder)) {
    const inside = await list(`${root}/${folder}/`);
    if (inside.some((entry) => !entry.directory && entry.name === file))
      files.push(`${folder}/${file}`);
    const folders = inside
      .filter(
        ({ directory, name }) =>
          directory && name !== "." && name !== ".." && !name.includes("/"),
      )
      .map(({ name }) => name)
      .sort()
      .slice(0, maxFolders);
    for (const name of folders) {
      try {
        const deeper = await list(`${root}/${folder}/${name}/`);
        if (deeper.some((entry) => !entry.directory && entry.name === file))
          nested.push(`${folder}/${name}/${file}`);
      } catch (error) {
        // One folder the remote user cannot read does not hide the others.
        if (signal.aborted) throw error;
      }
    }
  }
  if (top.some((entry) => !entry.directory && entry.name === `.${file}`))
    files.push(`.${file}`);
  return [...files, ...nested];
}

export function validateConfiguration(value: string) {
  if (
    !value ||
    new TextEncoder().encode(value).length > 4096 ||
    /[\x00-\x1f\x7f]/.test(value)
  )
    return t("Enter the path of a devcontainer.json file.");
}

/**
 * What a rendered project shows about the installation's default template:
 *
 * - `applied`: the container was built from it. A template is materialized
 *   beside the configuration cxz wrote, so a Compose file from there is proof.
 * - `unknown`: no file of the project's own was found, which is what a project
 *   on the template looks like, and also one with several files to choose from.
 *
 * A file that leads out of the workspace is left out and named in the note, so
 * what is missing then is not a sign of the template.
 */
export function defaultTemplate(
  reply: Pick<RenderDevcontainerReply, "files" | "note">,
): "applied" | "unknown" | undefined {
  const config = reply.files.find((entry) => entry.name === file);
  if (config) {
    const root = config.source.slice(0, -file.length);
    if (
      root.endsWith("/") &&
      reply.files.some((entry) => entry.source.startsWith(`${root}templates/`))
    )
      return "applied";
  }
  return reply.note.includes(omitted) ||
    reply.files.some((entry) => entry.name.startsWith("source/"))
    ? undefined
    : "unknown";
}
