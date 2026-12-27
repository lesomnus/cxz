import type { MessageInitShape } from "@bufbuild/protobuf";
import type { Project } from "#gen/cxz/project_pb";
import type { ProjectRefSchema } from "#gen/cxz/project_svc_pb";

export function projectFixtureId(index = 1) {
  const id = new Uint8Array(16);
  id[6] = 0x80;
  id[8] = 0x80;
  id[9] = 7;
  new DataView(id.buffer).setUint32(12, index);
  return id;
}

export function matchesProject(
  project: Project,
  ref?: MessageInitShape<typeof ProjectRefSchema>,
) {
  const key = ref?.key;
  if (key?.case === "id")
    return (
      project.id.length === key.value.length &&
      project.id.every((b, i) => b === key.value[i])
    );
  return key?.case === "alias" && key.value === project.alias;
}
