import { expect, it } from "vitest";
import { fileBytes, openFile } from "./file-draft";

const bytes = (text: string) => new TextEncoder().encode(text);

it("keeps line endings and the byte order mark of an edited file", () => {
  const file = openFile(bytes("\uFEFFone\r\ntwo\r\n"), true);
  expect(file).toMatchObject({ crlf: true, bom: true, executable: true });
  const text = "one\ntwo\nthree\n";
  expect(fileBytes({ ...file, text, edited: true })).toEqual(
    bytes("\uFEFFone\r\ntwo\r\nthree\r\n"),
  );
});

it("returns an untouched file byte for byte", () => {
  const mixed = bytes("one\r\ntwo\n");
  expect(fileBytes(openFile(mixed))).toBe(mixed);
});

it.each([
  ["a zero byte", new Uint8Array([65, 0])],
  ["what is not UTF-8", new Uint8Array([255, 254])],
])("does not take %s for text", (_, data) => {
  const file = openFile(data);
  expect(file.text).toBeUndefined();
  expect(fileBytes(file)).toBe(data);
});
