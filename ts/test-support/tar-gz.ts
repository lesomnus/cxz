import { gzipSync } from "node:zlib";

export type TarFile = { path: string; text: string; executable?: boolean };

/** A gzipped tar of a few small files. */
export function tarGz(files: readonly TarFile[]) {
  const blocks = files.flatMap(({ path, text, executable }) => {
    const data = Buffer.from(text);
    const head = Buffer.alloc(512);
    const octal = (value: number, at: number, length: number) =>
      head.write(value.toString(8).padStart(length - 1, "0"), at);
    head.write(path, 0);
    octal(executable ? 0o755 : 0o644, 100, 8);
    octal(0, 108, 8);
    octal(0, 116, 8);
    octal(data.length, 124, 12);
    octal(0, 136, 12);
    head.write("        0", 148);
    head.write("ustar\u000000", 257);
    octal(
      head.reduce((sum, byte) => sum + byte, 0),
      148,
      7,
    );
    head[155] = 0x20;
    const body = Buffer.alloc(Math.ceil(data.length / 512) * 512);
    data.copy(body);
    return [head, body];
  });
  return gzipSync(Buffer.concat([...blocks, Buffer.alloc(1024)]));
}
