import type { Connection } from "#src/shared/api/connection.ts";
import { Code, ConnectError } from "@connectrpc/connect";
import type { Project } from "#gen/cxz/project_pb";
import { t } from "#src/shared/i18n/i18n.ts";
import { trustFindings, type TrustFinding } from "./config-trust";
import { running, starting } from "./project-state";

type Target = Pick<Connection, "projects" | "store"> & {
  inventory: Pick<Connection["inventory"], "refresh">;
};

// The container's lifecycle, one function per RPC so that what a button says
// and what it calls cannot drift apart. Stopping keeps the container, starting
// makes the project run -- building one when there is none -- and removing
// throws it away. None of them touches the project, its sessions or their
// conversations.
// See docs/plans/project-lifecycle-api.md.
type Control = (
  request: {
    ref: { key: { case: "id"; value: Uint8Array } };
    clientId: string;
    trustConfig?: boolean;
    config?: string;
  },
  options: { timeoutMs: number },
) => Promise<Project>;

const controlTimeout = 120_000;
// A new container builds its image first. `cxz project up` allows as long, and
// a call that ends takes the build down with it.
const buildTimeout = 30 * 60_000;

async function control(
  c: Target,
  project: Project,
  call: Control,
  extra: { trustConfig?: boolean; config?: string } = {},
  timeoutMs = controlTimeout,
) {
  const updated = await call(
    {
      ref: { key: { case: "id", value: project.id } },
      clientId: crypto.randomUUID(),
      ...extra,
    },
    { timeoutMs },
  );
  c.store.apply("cxz.Project", [{ id: updated.id, value: updated }]);
  c.inventory.refresh();
  return updated;
}

export const stopContainer = (c: Target, project: Project) =>
  control(c, project, c.projects.stop as Control);
// `trusted` is the answer to the question a start can come back with: the
// configuration asks for something dangerous, and these are the findings a
// person was shown and said yes to. See config-trust.ts. `config` is the file
// the project uses from now on; left out, it keeps the one it has.
//
// A first start pulls and builds images, which may outlast this call, and the
// connection may not. Neither says that the start failed, so the project is
// asked what became of it: one that is still being started is an answer, and
// whoever shows the project says so until it settles.
export async function startContainer(
  c: Target,
  project: Project,
  trusted = false,
  config?: string,
) {
  try {
    return await control(
      c,
      project,
      c.projects.start as Control,
      {
        ...(trusted ? { trustConfig: true } : {}),
        ...(config ? { config } : {}),
      },
      config ? buildTimeout : undefined,
    );
  } catch (error) {
    if (!lost(error)) throw error;
    const now = await whatBecameOf(c, project);
    if (starting(now) || running(now)) return now;
    const { error: reason, provisionAttempt } = now.status ?? {};
    // What was recorded before this start is not what became of it.
    if (
      reason &&
      (reason !== project.status?.error ||
        provisionAttempt !== project.status.provisionAttempt)
    )
      throw new Error(reason);
    throw error;
  }
}

/**
 * What starting the project with another file would ask or be refused for,
 * found out while it still has its container. `agreed` is what a person was
 * shown and said yes to. The answer is what to show them first: it is not what
 * they were shown, or getting the image brought up more. Nothing is left to
 * ask when there is none, and a refusal is thrown.
 */
export async function checkContainer(
  c: Target,
  project: Project,
  config: string,
  agreed?: TrustFinding[],
): Promise<TrustFinding[] | undefined> {
  // Getting an image may be part of it.
  const check = async (trustConfig: boolean) => {
    try {
      await c.projects.check(
        {
          ref: { key: { case: "id", value: project.id } },
          config,
          trustConfig,
        },
        { timeoutMs: buildTimeout },
      );
    } catch (error) {
      const asked = trustFindings(error);
      if (asked) return asked;
      // An older manager cannot say. It does when it starts the project.
      if (error instanceof ConnectError && error.code === Code.Unimplemented)
        return;
      throw error;
    }
  };
  const same = (a: TrustFinding[], b: TrustFinding[]) =>
    a.length === b.length && a.every(({ text }, i) => text === b[i]!.text);
  const asked = await check(false);
  if (!asked) return;
  if (!agreed || !same(asked, agreed)) return asked;
  const more = await check(true);
  // Only what the image added; the question is all of it.
  return more && ((await check(false)) ?? more);
}

/** The call ended without the server's word on what it asked for. */
function lost(error: unknown) {
  return (
    error instanceof ConnectError &&
    ([Code.DeadlineExceeded, Code.Unavailable, Code.Canceled].includes(
      error.code,
    ) ||
      // What `fetch` throws when there is no answer at all.
      error.cause instanceof TypeError)
  );
}

const RETRY_MS = 2_000;
const RETRIES = 15;

async function whatBecameOf(c: Target, project: Project) {
  for (let i = 0; ; i++) {
    try {
      const now = await c.projects.get(
        {
          ref: { key: { case: "id", value: project.id } },
          select: { all: true },
        },
        { timeoutMs: 10_000 },
      );
      c.store.apply("cxz.Project", [{ id: now.id, value: now }]);
      c.inventory.refresh();
      return now;
    } catch {
      if (i >= RETRIES)
        throw new Error(
          t(
            "The connection was lost while the project was starting. It may still be; its state is shown here once the connection is back.",
          ),
        );
      await new Promise((resolve) => setTimeout(resolve, RETRY_MS));
    }
  }
}
export const removeContainer = (c: Target, project: Project) =>
  control(c, project, c.projects.remove as Control);
