import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import {
  ProjectResourcesSchema,
  ProjectResourceSource,
} from "#gen/cxz/project_svc_pb";
import {
  resourceChange,
  resourceDraft,
  resourceRows,
  resourceSource,
} from "./kubernetes-project-resources";

const data = create(ProjectResourcesSchema, {
  requests: {
    inherited: true,
    installation: { cpu: "500m", memory: "1Gi" },
    effective: {
      cpu: { value: "500m", source: ProjectResourceSource.INSTALLATION },
      memory: {
        value: "2Gi",
        source: ProjectResourceSource.POD_TEMPLATE,
        template: "PodTemplate size",
      },
    },
    running: { cpu: "250m" },
  },
  limits: {
    project: { memory: "8Gi", "nvidia.com/gpu": "1" },
    installation: { memory: "4Gi" },
    running: { cpu: "4", memory: "8Gi" },
    clusterSet: ["cpu"],
  },
});

describe("Kubernetes project resources", () => {
  it("starts from the installation's values while they are inherited", () => {
    expect(resourceDraft(data.requests)).toEqual({
      own: false,
      cpu: "500m",
      memory: "1Gi",
    });
    expect(resourceDraft(data.limits)).toEqual({
      own: true,
      cpu: "",
      memory: "8Gi",
    });
  });

  it("asks only for what was changed", () => {
    const draft = (own: boolean, cpu: string, memory: string) => ({
      own,
      cpu,
      memory,
    });
    // Inherited and left so, whatever the fields say.
    expect(
      resourceChange(data.requests, draft(false, "9", "")),
    ).toBeUndefined();
    // The same values as the project's own are a change: they no longer follow.
    expect(resourceChange(data.requests, draft(true, "500m", "1Gi"))).toEqual({
      values: { cpu: "500m", memory: "1Gi" },
    });
    expect(
      resourceChange(data.limits, draft(true, "", " 8Gi ")),
    ).toBeUndefined();
    expect(resourceChange(data.limits, draft(true, " 2 ", ""))).toEqual({
      values: { cpu: "2" },
    });
    expect(resourceChange(data.limits, draft(false, "", "8Gi"))).toEqual({
      inherit: true,
    });
  });

  it("lists each resource with where its next value comes from", () => {
    const rows = resourceRows(data);
    expect(rows.map(({ list, name }) => `${list}.${name}`)).toEqual([
      "requests.cpu",
      "requests.memory",
      "limits.cpu",
      "limits.memory",
      "limits.nvidia.com/gpu",
    ]);
    expect(rows[0]).toMatchObject({ project: undefined, running: "250m" });
    expect(resourceSource(rows[0]!.next)).toBe("");
    expect(resourceSource(rows[1]!.next)).toBe("PodTemplate size");
    expect(rows[2]).toMatchObject({ running: "4", clusterSet: true });
  });
});
