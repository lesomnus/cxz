import type { Project } from "#gen/cxz/project_pb";
import { projectId, projectRef } from "./project-id";
import { useRef } from "react";

export function useProject(projects: readonly Project[], selected?: string) {
  const remembered = useRef<{ handle: string; id: string } | undefined>(
    undefined,
  );
  if (!selected) return projects[0];
  const { key } = projectRef(selected);
  const found = projects.find((p) =>
    key.case === "alias"
      ? p.alias === key.value
      : p.id.length === key.value.length &&
        p.id.every((b, i) => b === key.value[i]),
  );
  if (found) {
    remembered.current = { handle: selected, id: projectId(found) };
    return found;
  }
  if (remembered.current?.handle === selected)
    return projects.find((p) => projectId(p) === remembered.current?.id);
}
