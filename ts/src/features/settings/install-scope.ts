export type InstallScope = {
  workspace_root: string;
  image: string;
  container: string;
  state: string;
  pending?: { workspace_root: string; image: string };
  projects: { name: string; workspace: string; running: boolean }[];
  error?: string;
};

/** Whether a directory is a root or below it, both being absolute paths. */
export function within(root: string, path: string) {
  const base = root.replace(/\/+$/, "");
  return path === base || path.startsWith(`${base}/`);
}

/** An absolute path without "." and "..", or undefined for anything else. */
export function cleanRoot(value: string) {
  const path = value.trim();
  if (!path.startsWith("/") || /[\x00-\x1f]/.test(path)) return undefined;
  const parts = path.split("/").filter(Boolean);
  if (parts.some((part) => part === "." || part === "..")) return undefined;
  return `/${parts.join("/")}`;
}

/** Keeps the image: without one, `install --recreate` builds another. */
export function installCommand(root: string, image: string) {
  const quote = (value: string) =>
    /^[\w@%+=:,./-]+$/.test(value)
      ? value
      : `'${value.replaceAll("'", `'\\''`)}'`;
  return `cxz install --recreate --workspace-root ${quote(root)} --image ${quote(image)}`;
}
