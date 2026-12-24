/** A file being edited. What is not text is kept as it came. */
export type FileDraft = {
  data: Uint8Array;
  executable: boolean;
  text?: string;
  edited?: boolean;
  crlf?: boolean;
  bom?: boolean;
};

/** Text is what decodes as UTF-8 and holds no zero byte. */
export function openFile(data: Uint8Array, executable = false): FileDraft {
  const file = { data, executable };
  if (data.includes(0)) return file;
  try {
    const text = new TextDecoder("utf-8", {
      fatal: true,
      ignoreBOM: true,
    }).decode(data);
    return {
      ...file,
      text,
      crlf: /\r?\n/.exec(text)?.[0] === "\r\n",
      bom: text.startsWith("\uFEFF"),
    };
  } catch {
    return file;
  }
}

/** An editor drops the line endings and the byte order mark a file came with. */
export function fileBytes(file: FileDraft): Uint8Array {
  if (file.text === undefined || !file.edited) return file.data;
  const text = file.text.replace(/\r?\n/g, file.crlf ? "\r\n" : "\n");
  const bom = file.bom && !text.startsWith("\uFEFF") ? "\uFEFF" : "";
  return new TextEncoder().encode(bom + text);
}
