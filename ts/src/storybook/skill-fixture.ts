import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { SkillActivationSchema, SkillSchema } from "#gen/cxz/skill_pb";
import {
  SkillActivationWatchResponseSchema,
  SkillContentSchema,
  SkillInspectionSchema,
  SkillWatchResponseSchema,
} from "#gen/cxz/skill_svc_pb";
import type { Project } from "#gen/cxz/project_pb";
import type { Connection } from "#src/shared/api/connection.ts";
import { projectFixtureId } from "./project-id";

const text = (value: string) => new TextEncoder().encode(value);
const untilAborted = (signal?: AbortSignal) =>
  new Promise<void>((resolve) => {
    if (signal?.aborted) resolve();
    else signal?.addEventListener("abort", () => resolve(), { once: true });
  });

/** A library to look at; what is changed in it lasts as long as the story. */
export function skillFixture(c: Connection, project: Project) {
  const skills = new Map(
    [
      [
        "code-review",
        "Reviews a change for correctness before it is pushed",
        true,
      ],
      [
        "deploy",
        "Ships a release to the staging cluster and verifies it",
        false,
      ],
    ].map(([name, desc, enabled], i) => [
      name as string,
      create(SkillSchema, {
        id: projectFixtureId(300 + i),
        name: name as string,
        desc: desc as string,
        digest: `sha256:${String(i + 1).repeat(64)}`,
        enabled: enabled as boolean,
        source:
          name === "deploy"
            ? {
                body: {
                  case: "ref",
                  value: {
                    url: "https://example.com/skills.tar.gz",
                    digest: `sha256:${"a".repeat(64)}`,
                  },
                },
              }
            : undefined,
        dateUpdated: timestampFromDate(new Date("2026-10-20T09:30:00Z")),
      }),
    ]),
  );
  const decision = create(SkillActivationSchema, {
    id: projectFixtureId(310),
    skill: { name: "deploy" },
    project: { id: project.id },
    enabled: true,
  });
  const find = (name: unknown) => skills.get(String(name))!;
  c.skills.watch = async function* (_request, options) {
    yield create(SkillWatchResponseSchema, {
      items: [...skills.values()].map((value) => ({ id: value.id, value })),
    });
    await untilAborted(options?.signal);
  };
  c.skills.get = async (request) => find(request.ref?.key?.value);
  c.skills.patch = async (request) => {
    const next = create(SkillSchema, {
      ...find(request.ref?.key?.value),
      ...(request.enabled === undefined ? {} : { enabled: request.enabled }),
    });
    skills.set(next.name, next);
    return next;
  };
  c.skills.inspect = async () =>
    create(SkillInspectionSchema, {
      source: {
        body: { case: "ref", value: { digest: `sha256:${"b".repeat(64)}` } },
      },
      skills: [{ path: "skills/deploy", name: "deploy" }],
      chosen: {
        path: "skills/deploy",
        name: "deploy",
        desc: "Ships a release to the production cluster",
        files: [
          { path: "SKILL.md", size: 512n },
          { path: "scripts/run.sh", size: 64n, executable: true },
        ],
      },
    });
  c.skills.download = async (request) => {
    const { name, desc } = find(request.key?.value);
    return create(SkillContentSchema, {
      files: [
        {
          path: "SKILL.md",
          data: text(`---\nname: ${name}\ndescription: ${desc}\n---\n`),
        },
        {
          path: "scripts/run.sh",
          data: text("#!/bin/sh\necho ready\n"),
          executable: true,
        },
      ],
    });
  };
  c.skillActivations.watch = async function* (_request, options) {
    yield create(SkillActivationWatchResponseSchema, {
      items: [{ id: decision.id, value: decision }],
    });
    await untilAborted(options?.signal);
  };
  c.skillActivations.patch = async (request) =>
    create(SkillActivationSchema, {
      ...decision,
      enabled: !!request.enabled,
    });
}
