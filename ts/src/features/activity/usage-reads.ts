import { Code, ConnectError } from "@connectrpc/connect";
import {
  connectionProblemMessage,
  connectionState,
  type ConnectionProblem,
} from "#src/shared/api/connection-state.ts";
import { t } from "#src/shared/i18n/i18n.ts";

export type UsageSource<C> = {
  id: string;
  client?: C;
  problem?: ConnectionProblem;
};
/** `data` stays while it is read again, and goes when that fails. */
export type UsageRead<T> = {
  loading: boolean;
  data?: T;
  problem?: unknown;
};

export class UsageTimeout extends Error {
  constructor(readonly seconds: number) {
    super(`No answer within ${seconds} seconds.`);
  }
}

/** Why a connection's usage is not known, in words for its row. */
export function usageProblemMessage(problem: unknown): string {
  if (
    problem === "detached" ||
    problem === "unreachable" ||
    problem === "failed"
  )
    return connectionProblemMessage(problem);
  if (problem instanceof UsageTimeout)
    return t("No answer within {seconds} seconds.", {
      seconds: problem.seconds,
    });
  if (!(problem instanceof ConnectError))
    return problem instanceof Error ? problem.message : String(problem);
  const state = connectionState(problem.metadata);
  if (state) return connectionProblemMessage(state);
  switch (problem.code) {
    case Code.Unimplemented:
      return t("This version of cxz does not report usage. Update it.");
    case Code.PermissionDenied:
    case Code.Unauthenticated:
      return t("Refused: {reason}", { reason: problem.rawMessage });
    default:
      return problem.rawMessage;
  }
}

type Job<C> = {
  client?: C;
  problem?: ConnectionProblem;
  version: string;
  cancel: () => void;
};

/**
 * One question put to every connection at once. Each has its own deadline and
 * its answer is published when it comes, so a slow one holds up only its row.
 */
export class UsageReads<C, T> {
  private reads: ReadonlyMap<string, UsageRead<T>> = new Map();
  private readonly jobs = new Map<string, Job<C>>();
  private readonly listeners = new Set<() => void>();

  constructor(private readonly timeoutMs: number) {}

  snapshot = () => this.reads;
  subscribe = (changed: () => void) => {
    this.listeners.add(changed);
    return () => void this.listeners.delete(changed);
  };

  /**
   * Asks the connections that were not asked yet. The same version is the same
   * question: a list that changed does not ask the others again.
   */
  sync(
    sources: readonly UsageSource<C>[],
    version: string,
    read: (client: C, signal: AbortSignal) => Promise<T>,
  ) {
    const next = new Map<string, UsageRead<T>>();
    const started: (() => void)[] = [];
    let changed = sources.length !== this.reads.size;
    for (const { id, client, problem } of sources) {
      const job = this.jobs.get(id);
      const previous = this.reads.get(id);
      if (
        job &&
        previous &&
        job.version === version &&
        job.client === client &&
        job.problem === problem
      ) {
        next.set(id, previous);
        continue;
      }
      changed = true;
      job?.cancel();
      if (client === undefined) {
        this.jobs.set(id, { problem, version, cancel: () => {} });
        next.set(id, { loading: !problem, problem });
        continue;
      }
      next.set(id, {
        loading: true,
        data: job?.client === client ? previous?.data : undefined,
      });
      started.push(() => this.start(id, client, problem, version, read));
    }
    for (const [id, job] of this.jobs)
      if (!next.has(id)) {
        job.cancel();
        this.jobs.delete(id);
      }
    if (changed) this.publish(next);
    for (const start of started) start();
  }

  dispose() {
    for (const { cancel } of this.jobs.values()) cancel();
    this.jobs.clear();
    this.reads = new Map();
  }

  private start(
    id: string,
    client: C,
    problem: ConnectionProblem | undefined,
    version: string,
    read: (client: C, signal: AbortSignal) => Promise<T>,
  ) {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    const job: Job<C> = {
      client,
      problem,
      version,
      cancel: () => {
        clearTimeout(timer);
        controller.abort();
      },
    };
    this.jobs.set(id, job);
    const settle = (result: UsageRead<T>) => {
      if (this.jobs.get(id) !== job || controller.signal.aborted) return;
      clearTimeout(timer);
      this.publish(new Map(this.reads).set(id, result));
    };
    // The deadline is kept here and not left to the call: whatever ignores its
    // signal would otherwise stay "loading" for good.
    timer = setTimeout(() => {
      settle({
        loading: false,
        problem: new UsageTimeout(Math.round(this.timeoutMs / 1000)),
      });
      controller.abort();
    }, this.timeoutMs);
    read(client, controller.signal).then(
      (data) => settle({ loading: false, data }),
      (problem: unknown) => settle({ loading: false, problem }),
    );
  }

  private publish(reads: ReadonlyMap<string, UsageRead<T>>) {
    this.reads = reads;
    for (const listener of this.listeners) listener();
  }
}
