import {
  create,
  fromBinary,
  type MessageInitShape,
  toBinary,
} from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { SkillSourceSchema } from "#gen/cxz/skill_pb";
import {
  type SkillAddRequest,
  type SkillAddRequestSchema,
  SkillService,
  SkillUploadSchema,
} from "#gen/cxz/skill_svc_pb";
import {
  inlineArchiveBytes,
  inlineSkillBytes,
  inlineSkillFiles,
  type SkillFile,
} from "#src/shared/content/skill-files.ts";
import { storedZip } from "#src/shared/content/zip.ts";
import { t } from "#src/shared/i18n/i18n.ts";
import type { Connection } from "./connection.ts";
import { gatewayFetch } from "./refusals.ts";

const piece = 1024 * 1024;
type Uploads = Pick<Connection, "baseUrl" | "inProcess" | "skills">;

/** Whether a skill is sent as its files, within the call that stores it. */
export const isInline = (files: readonly SkillFile[]) =>
  files.length <= inlineSkillFiles &&
  files.reduce((sum, { data }) => sum + data.length, 0) <= inlineSkillBytes;

/**
 * Sends an archive ahead of the call that names it by the digest answered here.
 * It is the Connect form of a client stream, which connect-web does not send. A
 * page can give all of the body only at once, and as a Blob of slices the
 * browser reads it from the disk as it goes.
 */
export async function uploadSkill(c: Uploads, archive: Blob): Promise<string> {
  try {
    const source = c.inProcess
      ? await c.skills.upload(messages(archive))
      : await post(c.baseUrl, body(archive));
    if (source.body.case !== "ref")
      throw new ConnectError("The upload was not acknowledged.", Code.Internal);
    return source.body.value.digest;
  } catch (error) {
    // One that does not know the call may hang up before it was all sent, and
    // then the page is not told why. It is, when there is nothing to send.
    const known =
      error instanceof ConnectError || c.inProcess
        ? error
        : await post(c.baseUrl, new Blob()).catch((reason) => reason);
    if (ConnectError.from(known).code === Code.Unimplemented)
      throw new ConnectError(
        t(
          "This Manager is too old for a skill this large. Update cxz there, or make the skill smaller than 2 MiB.",
        ),
        Code.FailedPrecondition,
      );
    throw error;
  }
}

async function* messages(archive: Blob) {
  for (let at = 0; at < archive.size; at += piece)
    yield create(SkillUploadSchema, {
      size: at ? undefined : BigInt(archive.size),
      data: new Uint8Array(await archive.slice(at, at + piece).arrayBuffer()),
    });
}

/** The messages in their envelopes. */
function body(archive: Blob) {
  const parts: BlobPart[] = [];
  for (let at = 0; at < archive.size; at += piece) {
    const data = archive.slice(at, at + piece);
    const head = [
      ...(at
        ? []
        : toBinary(
            SkillUploadSchema,
            create(SkillUploadSchema, { size: BigInt(archive.size) }),
          )),
      0x12, // `data`, which is the last field.
      ...varint(data.size),
    ];
    const envelope = new DataView(new ArrayBuffer(5));
    envelope.setUint32(1, head.length + data.size);
    parts.push(envelope.buffer, new Uint8Array(head), data);
  }
  return new Blob(parts);
}

function varint(value: number) {
  const out: number[] = [];
  for (; value > 127; value >>>= 7) out.push((value & 127) | 128);
  return [...out, value];
}

async function post(baseUrl: string, body: Blob) {
  const { typeName } = SkillService;
  const { name } = SkillService.method.upload;
  const response = await gatewayFetch(
    `${baseUrl.replace(/\/$/, "")}/${typeName}/${name}`,
    {
      method: "POST",
      credentials: "same-origin",
      headers: {
        "Content-Type": "application/connect+proto",
        "Connect-Protocol-Version": "1",
      },
      body,
    },
  );
  if (!response.ok)
    throw new ConnectError(
      (await response.text()).trim() || response.statusText,
      response.status === 404 ? Code.Unimplemented : Code.Unknown,
    );
  const bytes = new Uint8Array(await response.arrayBuffer());
  let answer: Uint8Array | undefined;
  for (let at = 0; at + 5 <= bytes.length; ) {
    const size = new DataView(bytes.buffer, at + 1).getUint32(0);
    const message = bytes.subarray(at + 5, at + 5 + size);
    if (bytes[at]! & 2) {
      const { error } = JSON.parse(new TextDecoder().decode(message)) as {
        error?: { code?: string; message?: string };
      };
      if (error)
        throw new ConnectError(error.message ?? "", codeOf(error.code));
    } else answer = message;
    at += 5 + size;
  }
  if (!answer)
    throw new ConnectError("The upload was not acknowledged.", Code.Internal);
  return fromBinary(SkillSourceSchema, answer);
}

/** A code as it is written on the wire: `failed_precondition`. */
const codeOf = (name = "") =>
  Object.entries(Code).find(
    ([key, code]) =>
      typeof code === "number" &&
      key.replace(/(?!^)[A-Z]/g, "_$&").toLowerCase() === name,
  )?.[1] as Code | undefined;

const sent = new WeakMap<object, WeakMap<Blob, Promise<string>>>();

/**
 * The digest of an archive at a library, which is sent there once however often
 * it is asked about. `anew` is for one that the library does not have any more.
 */
function digestAt(
  library: object,
  archive: Blob,
  send: (archive: Blob) => Promise<string>,
  anew: boolean,
) {
  const known = sent.get(library) ?? new WeakMap<Blob, Promise<string>>();
  sent.set(library, known);
  let digest = anew ? undefined : known.get(archive);
  if (!digest) {
    digest = send(archive);
    known.set(archive, digest);
    digest.catch(() => known.delete(archive));
  }
  return digest;
}

/**
 * Asks something of a library about an archive, which is sent ahead when it is
 * too large to be in the question itself. What was sent waits an hour there, so
 * for one that is gone by then it is sent again.
 */
export async function withArchive<T>(
  library: object,
  archive: Blob,
  send: (archive: Blob) => Promise<string>,
  ask: (archive: { data: Uint8Array } | { digest: string }) => Promise<T>,
  gone: (error: unknown) => boolean,
): Promise<T> {
  if (archive.size <= inlineArchiveBytes)
    return ask({ data: new Uint8Array(await archive.arrayBuffer()) });
  const before = sent.get(library)?.has(archive) ?? false;
  try {
    return await ask({ digest: await digestAt(library, archive, send, false) });
  } catch (error) {
    if (!before || !gone(error)) throw error;
    return ask({ digest: await digestAt(library, archive, send, true) });
  }
}

/** What a call to a Manager has of a skill that it is to store. */
export type SkillContents = Pick<
  Exclude<MessageInitShape<typeof SkillAddRequestSchema>, SkillAddRequest>,
  "files" | "source" | "sourcePath" | "packed"
>;

/** A skill's files as such a call has them. */
export async function skillContents(
  c: Uploads,
  files: readonly SkillFile[],
): Promise<SkillContents> {
  if (isInline(files)) return { files: [...files] };
  const digest = await uploadSkill(c, storedZip(files));
  return {
    source: { body: { case: "ref" as const, value: { digest } } },
    packed: true,
  };
}
