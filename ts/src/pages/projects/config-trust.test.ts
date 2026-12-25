import { describe, expect, it } from "vitest";
import { Code, ConnectError } from "@connectrpc/connect";
import { BinaryWriter, WireType } from "@bufbuild/protobuf/wire";
import { trustFindings } from "./config-trust";

// What internal/configtrust sends: the findings between a fixed first and
// last line, and an ErrorInfo that says which question this is.
const message = [
  "devcontainer configuration requires explicit trust:",
  'configuration "/w/.devcontainer/docker-compose.yaml":  - "/services/dev/privileged": privileged container requested',
  'configuration merged devcontainer.compose:  - "/services/dev/volumes/5/source": Docker socket reference detected',
  "inspect these settings and explicitly pass --trust-config if trusted (configuration values omitted)",
].join("\n");

function refused(
  reason = "TRUST_REQUIRED",
  domain = "cxz.config",
  classes?: string,
) {
  const error = new ConnectError(message, Code.FailedPrecondition);
  const info = new BinaryWriter()
    .tag(1, WireType.LengthDelimited)
    .string(reason)
    .tag(2, WireType.LengthDelimited)
    .string(domain);
  if (classes !== undefined)
    info
      .tag(3, WireType.LengthDelimited)
      .bytes(
        new BinaryWriter()
          .tag(1, WireType.LengthDelimited)
          .string("classes")
          .tag(2, WireType.LengthDelimited)
          .string(classes)
          .finish(),
      );
  error.details = [{ type: "google.rpc.ErrorInfo", value: info.finish() }];
  return error;
}

describe("configuration trust", () => {
  it("lists the findings a person is asked to accept", () => {
    expect(trustFindings(refused())?.map((v) => v.text)).toEqual([
      'configuration "/w/.devcontainer/docker-compose.yaml":  - "/services/dev/privileged": privileged container requested',
      'configuration merged devcontainer.compose:  - "/services/dev/volumes/5/source": Docker socket reference detected',
    ]);
  });
  it("says what kind of access each finding is", () => {
    const kinds = (classes?: string) =>
      trustFindings(refused("TRUST_REQUIRED", "cxz.config", classes))?.map(
        (v) => v.kind,
      );
    expect(kinds("privilege,engine")).toEqual(["privilege", "engine"]);
    // One that a newer manager has is not to pass for harmless.
    expect(kinds("privilege,teleport")).toEqual(["privilege", "unknown"]);
    // An older manager, and one whose classes are not one for each line.
    for (const classes of [undefined, "", "privilege", "path,path,path"])
      expect(kinds(classes)).toEqual([undefined, undefined]);
  });
  it("asks only on the structured signal", () => {
    expect(
      trustFindings(new ConnectError(message, Code.FailedPrecondition)),
    ).toBeUndefined();
    expect(trustFindings(refused("PROJECT_LOGIN_REQUIRED"))).toBeUndefined();
    expect(
      trustFindings(refused("TRUST_REQUIRED", "cxz.auth")),
    ).toBeUndefined();
    expect(trustFindings(new Error(message))).toBeUndefined();
  });
});
