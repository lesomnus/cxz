import { readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { expect, it } from "vitest";

// A browser compiles an input's pattern with the `v` flag, and one it cannot
// compile it ignores, with nothing but a line in the console.
const root = fileURLToPath(new URL("../../", import.meta.url));
const patterns = readdirSync(root, { recursive: true, encoding: "utf8" })
  .filter((file) => file.endsWith(".tsx"))
  .flatMap((file) =>
    [
      ...readFileSync(root + file, "utf8").matchAll(
        /\spattern=(?:"([^"]*)"|\{([^}]*)\})/g,
      ),
    ].map(([, literal, expression]) => ({ file, literal, expression })),
  );

it("finds the patterns of the inputs", () => {
  expect(patterns.map(({ file }) => file)).toContain(
    "features/accounts/account-add-form.tsx",
  );
});
it.each(patterns)("$file: $literal compiles as a browser does it", (found) => {
  // One that is computed has to be tested where it is.
  expect(found.expression).toBeUndefined();
  expect(() => new RegExp(`^(?:${found.literal})$`, "v")).not.toThrow();
});
it("still holds an account's alias to its rule", () => {
  const { literal } = patterns.find(({ file }) =>
    file.endsWith("account-add-form.tsx"),
  )!;
  const alias = new RegExp(`^(?:${literal})$`, "v");
  for (const good of ["a", "work-2", "a".repeat(63)])
    expect(alias.test(good)).toBe(true);
  for (const bad of ["", "2a", "-a", "Work", "a_b", "a".repeat(64)])
    expect(alias.test(bad)).toBe(false);
});
