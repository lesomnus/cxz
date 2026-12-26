import { isFieldSet } from "@bufbuild/protobuf";
import {
  type RenderDevcontainerReply,
  RenderDevcontainerReplySchema,
} from "#gen/cxz/installation_pb";

/** What is known of a project's container; undefined is what is not. */
export type Standing = { defaultTemplate?: boolean; outdated?: boolean };

/** An older manager leaves both out, and so does one that cannot tell. */
export function standingOf(reply: RenderDevcontainerReply): Standing {
  const { defaultTemplate, outdated } = RenderDevcontainerReplySchema.field;
  return {
    defaultTemplate: isFieldSet(reply, defaultTemplate)
      ? reply.defaultTemplate
      : undefined,
    outdated: isFieldSet(reply, outdated) ? reply.outdated : undefined,
  };
}

/** Runs each, some at a time: every one may have the manager merge files. */
export async function eachOf<T>(
  items: readonly T[],
  atOnce: number,
  run: (item: T) => Promise<void>,
) {
  const left = [...items];
  const next = async () => {
    for (let item = left.shift(); item !== undefined; item = left.shift())
      await run(item);
  };
  await Promise.all(Array.from({ length: atOnce }, next));
}
