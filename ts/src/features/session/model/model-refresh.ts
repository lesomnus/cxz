import type { Client } from "@connectrpc/connect";
import type { SessionEvent } from "#gen/cxz/session_pb";
import type {
  SessionModelsReply,
  SessionRef,
  SessionService,
} from "#gen/cxz/session_svc_pb";
import { t } from "#src/shared/i18n/i18n.ts";

export const MODEL_REFRESH_TIMEOUT = 20_000;

/**
 * Asks the agent for its choices again. The reply only says whether it was
 * asked: the answer is a journal event, so this settles when that event reaches
 * the conversation, which shows it like any other catalog.
 */
export async function refreshModels(
  client: Pick<Client<typeof SessionService>, "models">,
  onEvent: (listener: (event: SessionEvent) => void) => () => void,
  request: { ref: SessionRef; runId: string; knownSeq: bigint },
  received: (reply: SessionModelsReply) => void,
  timeout = MODEL_REFRESH_TIMEOUT,
) {
  const { ref, runId, knownSeq } = request;
  let stop = () => {};
  let timer: ReturnType<typeof setTimeout> | undefined;
  // Listen first: a quick agent can answer before the reply arrives.
  const answered = new Promise<void>((resolve, reject) => {
    stop = onEvent((event) => {
      if (event.runId !== runId || event.seq <= knownSeq) return;
      if (event.kind === "models") resolve();
      if (event.kind === "models_status")
        reject(new Error(t("The agent could not report its model choices.")));
    });
    timer = setTimeout(
      () =>
        reject(
          new Error(
            t("The agent has not answered yet. These are the earlier choices."),
          ),
        ),
      timeout,
    );
  });
  // Until it is awaited below, a rejection here belongs to nobody.
  answered.catch(() => {});
  try {
    const reply = await client.models(
      { ref, refresh: true, runId, clientId: crypto.randomUUID() },
      { timeoutMs: timeout },
    );
    received(reply);
    if (!reply.refreshing)
      throw new Error(
        reply.status || t("The agent could not report its model choices."),
      );
    await answered;
  } finally {
    stop();
    clearTimeout(timer);
  }
}
