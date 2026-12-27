/** A file to pack; `executable` is all that is kept of its mode. */
export type ZipFile = {
  path: string;
  data: Uint8Array;
  executable: boolean;
};

/**
 * Files as a zip that does not compress them. It is only what they travel in:
 * the other side reads them out again. The names are to be UTF-8, and all of it
 * less than 4 GiB and 65,536 files.
 */
export function storedZip(files: readonly ZipFile[]): Blob {
  const parts: BlobPart[] = [];
  const directory: BlobPart[] = [];
  let offset = 0;
  let listed = 0;
  for (const { path, data, executable } of files) {
    const name = new TextEncoder().encode(path);
    const sum = crc32(data);
    // What the local header and the directory both say: version, flags (UTF-8),
    // method (stored), time, date (1980-01-01), checksum and lengths.
    const common = (view: DataView, at: number) => {
      view.setUint16(at, 20, true);
      view.setUint16(at + 2, 0x0800, true);
      view.setUint16(at + 8, 0x21, true);
      view.setUint32(at + 10, sum, true);
      view.setUint32(at + 14, data.length, true);
      view.setUint32(at + 18, data.length, true);
      view.setUint16(at + 22, name.length, true);
    };
    const local = new DataView(new ArrayBuffer(30));
    local.setUint32(0, 0x04034b50, true);
    common(local, 4);
    const entry = new DataView(new ArrayBuffer(46));
    entry.setUint32(0, 0x02014b50, true);
    entry.setUint16(4, (3 << 8) | 20, true); // Made on Unix, for the mode.
    common(entry, 6);
    entry.setUint32(
      38,
      (0o100000 | (executable ? 0o755 : 0o644)) * 65536,
      true,
    );
    entry.setUint32(42, offset, true);
    parts.push(local.buffer, name, data as Uint8Array<ArrayBuffer>);
    directory.push(entry.buffer, name);
    offset += 30 + name.length + data.length;
    listed += 46 + name.length;
  }
  const end = new DataView(new ArrayBuffer(22));
  end.setUint32(0, 0x06054b50, true);
  end.setUint16(8, files.length, true);
  end.setUint16(10, files.length, true);
  end.setUint32(12, listed, true);
  end.setUint32(16, offset, true);
  return new Blob([...parts, ...directory, end.buffer], {
    type: "application/zip",
  });
}

const table = Uint32Array.from({ length: 256 }, (_, n) => {
  for (let i = 0; i < 8; i++) n = n & 1 ? (n >>> 1) ^ 0xedb88320 : n >>> 1;
  return n;
});

function crc32(data: Uint8Array) {
  let sum = 0xffffffff;
  for (const byte of data) sum = (sum >>> 8) ^ table[(sum ^ byte) & 0xff]!;
  return (sum ^ 0xffffffff) >>> 0;
}
