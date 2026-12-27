import { inflateRawSync } from "node:zlib";
import { expect, it } from "vitest";
import { storedZip } from "./zip";

/** Reads a zip by its directory, as whoever unpacks it does. */
async function unzip(blob: Blob) {
  const bytes = Buffer.from(await blob.arrayBuffer());
  const end = bytes.lastIndexOf("PK\x05\x06");
  let at = bytes.readUInt32LE(end + 16);
  expect(at + bytes.readUInt32LE(end + 12)).toBe(end);
  return Array.from({ length: bytes.readUInt16LE(end + 10) }, () => {
    expect(bytes.readUInt32LE(at)).toBe(0x02014b50);
    const [size, name] = [
      bytes.readUInt32LE(at + 20),
      bytes.readUInt16LE(at + 28),
    ];
    const local = bytes.readUInt32LE(at + 42);
    expect(bytes.readUInt32LE(local)).toBe(0x04034b50);
    const from = local + 30 + bytes.readUInt16LE(local + 26);
    const method = bytes.readUInt16LE(at + 10);
    const data = bytes.subarray(from, from + size);
    const file = {
      path: bytes.toString("utf8", at + 46, at + 46 + name),
      mode: bytes.readUInt32LE(at + 38) >>> 16,
      crc: bytes.readUInt32LE(at + 16),
      text: (method ? inflateRawSync(data) : data).toString(),
    };
    at += 46 + name;
    return file;
  });
}

it("packs files with their names, modes and checksums", async () => {
  const text = (value: string) => new TextEncoder().encode(value);
  expect(
    await unzip(
      storedZip([
        { path: "SKILL.md", data: text("123456789"), executable: false },
        {
          path: "scripts/실행.sh",
          data: text("#!/bin/sh\n"),
          executable: true,
        },
        { path: "empty", data: new Uint8Array(), executable: false },
      ]),
    ),
  ).toEqual([
    // 0xcbf43926 is what CRC-32 is of these nine digits.
    { path: "SKILL.md", mode: 0o100644, crc: 0xcbf43926, text: "123456789" },
    expect.objectContaining({
      path: "scripts/실행.sh",
      mode: 0o100755,
      text: "#!/bin/sh\n",
    }),
    { path: "empty", mode: 0o100644, crc: 0, text: "" },
  ]);
});
