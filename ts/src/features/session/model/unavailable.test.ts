import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { SessionEventSchema } from "#gen/cxz/session_pb";
import { unavailableNotes } from "./unavailable";

describe("unavailableNotes", () => {
  it("says why content is missing, and nothing for a record that lost none", () => {
    const events = [
      create(SessionEventSchema, { seq: 1n, kind: "tool_call" }),
      create(SessionEventSchema, {
        seq: 2n,
        kind: "tool_result",
        unavailable: [
          {
            category: "work_detail",
            field: "text",
            state: "expired",
            bytes: 2048n,
          },
          { category: "provider_stream", field: "raw", state: "not_recorded" },
          { category: "work_detail", field: "payload", state: "volatile_lost" },
        ],
      }),
    ];
    expect(unavailableNotes(events)).toEqual([
      "Removed by the history storage limit: text (2.0 KiB).",
      "Not recorded: raw. The history policy has it off.",
      "Kept in memory only and lost at a restart: payload.",
    ]);
    expect(unavailableNotes(events.slice(0, 1))).toEqual([]);
  });
});
