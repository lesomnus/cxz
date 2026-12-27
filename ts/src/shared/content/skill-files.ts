import { parse } from "yaml";
import { t } from "#src/shared/i18n/i18n.ts";

/** A file as a skill library keeps it, a Manager's and a hub's alike. */
export type SkillFile = {
  path: string;
  data: Uint8Array;
  executable: boolean;
};
export type PickedSkill = { name: string; bytes: number; files: SkillFile[] };

/** An archive as a library is given it: a file, or where it is fetched. */
export type SkillArchive = { data: Blob } | { url: string };
/** A skill in an archive that was looked at, to be stored as it was seen. */
export type ArchivedSkill = {
  name: string;
  archive: SkillArchive;
  /** Of the archive. What a URL has is stored only while it still has this. */
  digest: string;
  path: string;
};
export type SkillToStore = PickedSkill | ArchivedSkill;

const MiB = 1024 * 1024;

/** What a library takes (internal/skillconfig/limits.go). */
export const maxSkillBytes = 16 * MiB;
export const maxSkillFiles = 2000;
/** The largest archive that is sent. One at a URL may be larger. */
export const maxArchiveBytes = 32 * MiB;
/** What is sent within a call. More goes ahead of it; see skill-upload.ts. */
export const inlineSkillBytes = 2 * MiB;
export const inlineSkillFiles = 512;
export const inlineArchiveBytes = 5 * MiB;

/** For somebody who is told that it is too much, so never less than it is. */
export const inMiB = (bytes: number) => Math.ceil((bytes / MiB) * 10) / 10;

/** What desktops and version control leave in a directory. */
const clutter = /(^|\/)(\.git|\.DS_Store|Thumbs\.db)(\/|$)/;

/**
 * A skill out of a picked directory, or out of files picked by themselves. Its
 * name is what its SKILL.md says. A browser does not tell whether a file is
 * executable, so one that begins with `#!` is taken to be.
 */
export async function readSkill(picked: readonly File[]): Promise<PickedSkill> {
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
    throw new Error(
      t(
        "It has {count} files and {size} MiB. A skill holds at most 2,000 files and 16 MiB. Leave out what it does not need, such as installed dependencies.",
        { count: files.length, size: inMiB(bytes) },
      ),
    );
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
          data,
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
