import {
  create,
  fromBinary,
  toBinary,
  type MessageShape,
} from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { afterEach, expect, it, vi } from "vitest";
import { SkillSourceSchema } from "#gen/cxz/skill_pb";
import { SkillUploadSchema } from "#gen/cxz/skill_svc_pb";
import type { Connection } from "./connection";
import { skillContents, uploadSkill } from "./skill-upload";

afterEach(() => vi.unstubAllGlobals());

const c = {
  baseUrl: "https://cxz.test/c/box/",
  inProcess: false,
} as unknown as Connection;
const envelope = (flags: number, message: Uint8Array) => {
  const head = new DataView(new ArrayBuffer(5));
  head.setUint8(0, flags);
  head.setUint32(1, message.length);
  return [new Uint8Array(head.buffer), message as Uint8Array<ArrayBuffer>];
};
const text = (value: string) => new TextEncoder().encode(value);
const answered = (digest: string) =>
  new Response(
    new Blob([
      ...envelope(
        0,
        toBinary(
          SkillSourceSchema,
          create(SkillSourceSchema, {
            body: { case: "ref", value: { digest } },
          }),
        ),
      ),
      ...envelope(2, text("{}")),
    ]),
  );
const refused = (code: string, message: string) =>
  new Response(
    new Blob(envelope(2, text(JSON.stringify({ error: { code, message } })))),
  );

async function received(body: Blob) {
  const bytes = new Uint8Array(await body.arrayBuffer());
  const messages: MessageShape<typeof SkillUploadSchema>[] = [];
  for (let at = 0; at < bytes.length; ) {
    const size = new DataView(bytes.buffer, at + 1).getUint32(0);
    messages.push(
      fromBinary(SkillUploadSchema, bytes.subarray(at + 5, at + 5 + size)),
    );
    at += 5 + size;
  }
  return messages;
}

it("sends an archive in pieces that say how long it is", async () => {
  const fetch = vi.fn(async (_url: string, _init: RequestInit) =>
    answered("sha256:x"),
  );
  vi.stubGlobal("fetch", fetch);
  const data = Uint8Array.from(
    { length: 2.5 * 1024 * 1024 },
    (_, i) => i % 251,
  );
  expect(await uploadSkill(c, new Blob([data]))).toBe("sha256:x");
  const [url, init] = fetch.mock.calls[0]!;
  expect(url).toBe("https://cxz.test/c/box/cxz.SkillService/Upload");
  expect(init).toMatchObject({
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/connect+proto" },
  });
  // A Blob, which a browser reads as it sends it.
  const messages = await received(init.body as Blob);
  expect(messages.map(({ size, data }) => [size, data.length])).toEqual([
    [BigInt(data.length), 1 << 20],
    [0n, 1 << 20],
    [0n, 1 << 19],
  ]);
  expect(
    Buffer.concat(messages.map(({ data }) => data)).equals(Buffer.from(data)),
  ).toBe(true);
});

it("says why an archive is not taken", async () => {
  vi.stubGlobal("fetch", async () =>
    refused("invalid_argument", "the archive has too much"),
  );
  const error = await uploadSkill(c, new Blob(["x"])).catch((error) => error);
  expect(error).toMatchObject({
    code: Code.InvalidArgument,
    rawMessage: "the archive has too much",
  });
  vi.stubGlobal("fetch", async () => new Response("no\n", { status: 403 }));
  await expect(uploadSkill(c, new Blob(["x"]))).rejects.toThrow("no");
});

it("asks for an update of a Manager that does not know the call", async () => {
  const old = async () => refused("unimplemented", "unknown method Upload");
  // It may hang up on what is still being sent.
  for (const first of [
    old,
    async () => new Response("404 page not found", { status: 404 }),
    async () => Promise.reject(new TypeError("Failed to fetch")),
  ]) {
    vi.stubGlobal("fetch", vi.fn(old).mockImplementationOnce(first));
    const error = await uploadSkill(c, new Blob(["x"])).catch((error) => error);
    expect(ConnectError.from(error).rawMessage).toContain(
      "too old for a skill",
    );
  }
  // One that is only away is not taken for that.
  vi.stubGlobal("fetch", () =>
    Promise.reject(new TypeError("Failed to fetch")),
  );
  await expect(uploadSkill(c, new Blob(["x"]))).rejects.toThrow(
    "Failed to fetch",
  );
});

it("sends files in the call, and more of them as an archive ahead of it", async () => {
  const fetch = vi.fn(async (_url: string, _init: RequestInit) =>
    answered("sha256:x"),
  );
  vi.stubGlobal("fetch", fetch);
  const file = (size: number, path = "a") => ({
    path,
    data: new Uint8Array(size),
    executable: false,
  });
  const small = [file(2 * 1024 * 1024)];
  expect(await skillContents(c, small)).toEqual({ files: small });
  expect(fetch).not.toHaveBeenCalled();
  const ahead = {
    source: { body: { case: "ref", value: { digest: "sha256:x" } } },
    packed: true,
  };
  expect(await skillContents(c, [...small, file(1, "b")])).toEqual(ahead);
  expect(
    await skillContents(
      c,
      Array.from({ length: 513 }, (_, i) => file(0, String(i))),
    ),
  ).toEqual(ahead);
});
