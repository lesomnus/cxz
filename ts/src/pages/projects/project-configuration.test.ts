import { create } from "@bufbuild/protobuf";
import { describe, expect, it, vi } from "vitest";
import { RenderDevcontainerReplySchema } from "#gen/cxz/installation_pb";
import { ProjectSchema } from "#gen/cxz/project_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import {
  configurationFiles,
  defaultTemplate,
  validateConfiguration,
} from "./project-configuration";

const project = create(ProjectSchema, {
  id: new Uint8Array(16).fill(1),
  status: { remoteWorkspace: "/workspace" },
});
type Tree = Record<string, string[]>;

// Names ending in "/" are directories. A path that is not in the tree fails.
function browse(tree: Tree) {
  const paths = vi.fn(async function* ({ path }: { path: string }) {
    const names = tree[path];
    if (!names) throw new Error(`cannot list ${path}`);
    // One name a reply: the server streams a directory in pieces.
    for (const name of names)
      yield {
        entries: [
          { name: name.replace(/\/$/, ""), directory: name.endsWith("/") },
        ],
      };
  });
  return { paths, c: { projects: { paths } } as unknown as Connection };
}
const find = (tree: Tree, of = project) =>
  configurationFiles(browse(tree).c, of, new AbortController().signal);

describe("devcontainer files of a workspace", () => {
  it("lists the files in the order the manager looks for them", async () => {
    await expect(
      find({
        "/workspace/": [".devcontainer/", ".devcontainer.json", "src/"],
        "/workspace/.devcontainer/": [
          "../",
          "./",
          "web/",
          "devcontainer.json",
          "api/",
          "scripts/",
        ],
        "/workspace/.devcontainer/api/": ["devcontainer.json"],
        "/workspace/.devcontainer/web/": ["devcontainer.json", "Dockerfile"],
        "/workspace/.devcontainer/scripts/": ["setup.sh"],
      }),
    ).resolves.toEqual([
      ".devcontainer/devcontainer.json",
      ".devcontainer.json",
      ".devcontainer/api/devcontainer.json",
      ".devcontainer/web/devcontainer.json",
    ]);
  });
  it("does not look into a folder that is not there", async () => {
    const { c, paths } = browse({ "/workspace/": ["src/"] });
    await expect(
      configurationFiles(c, project, new AbortController().signal),
    ).resolves.toEqual([]);
    expect(paths).toHaveBeenCalledOnce();
  });
  it("keeps what it found when one folder cannot be read", async () => {
    await expect(
      find({
        "/workspace/": [".devcontainer/"],
        "/workspace/.devcontainer/": ["private/", "web/"],
        "/workspace/.devcontainer/web/": ["devcontainer.json"],
      }),
    ).resolves.toEqual([".devcontainer/web/devcontainer.json"]);
  });
  it("reports a workspace that cannot be listed", async () => {
    await expect(find({})).rejects.toThrow("cannot list /workspace/");
  });
  it("asks nothing before the workspace is known", async () => {
    await expect(find({}, create(ProjectSchema))).resolves.toEqual([]);
  });
});

it("accepts a path and refuses what cannot be one", () => {
  expect(validateConfiguration(".devcontainer/devcontainer.json")).toBe(
    undefined,
  );
  expect(validateConfiguration("/srv/app/.devcontainer.json")).toBe(undefined);
  for (const value of ["", "a\nb", "a\0b", "a".repeat(4097)])
    expect(validateConfiguration(value)).toBeTruthy();
});

describe("default template", () => {
  const rendered = (...files: [name: string, source: string][]) =>
    create(RenderDevcontainerReplySchema, {
      files: files.map(([name, source]) => ({ name, source })),
    });
  const written = [
    "devcontainer.json",
    "/state/projects/p/devcontainer.json",
  ] as [string, string];
  it("is certain when the container's Compose file is the template's", () => {
    expect(
      defaultTemplate(
        rendered(written, [
          "compose/01-docker-compose.yaml",
          "/state/projects/p/templates/abc/docker-compose.yaml",
        ]),
      ),
    ).toBe("applied");
  });
  it("is not certain when only the project's own file is missing", () => {
    expect(defaultTemplate(rendered(written))).toBe("unknown");
  });
  it("says nothing when the project's own file was left out", () => {
    const reply = rendered(written);
    reply.note =
      'Not shown: "/w/.devcontainer/devcontainer.json" is outside the project\'s workspace /w. This devcontainer is image or Dockerfile based, so there are no Compose files to merge.';
    expect(defaultTemplate(reply)).toBeUndefined();
  });
  it("says nothing about a project with its own file", () => {
    expect(
      defaultTemplate(
        rendered(
          written,
          ["source/devcontainer.json", "/w/.devcontainer/devcontainer.json"],
          // A folder of the workspace that happens to be called templates.
          ["compose/01-docker-compose.yaml", "/w/templates/compose.yaml"],
        ),
      ),
    ).toBeUndefined();
  });
});
