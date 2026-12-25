import { expect, test } from "vitest";
import { cleanRoot, installCommand, within } from "./install-scope";

test("a project is within a root by whole path segments", () => {
  expect(within("/home/me", "/home/me")).toBe(true);
  expect(within("/home/me/", "/home/me/a")).toBe(true);
  expect(within("/home/me", "/home/me2")).toBe(false);
  expect(within("/", "/srv")).toBe(true);
});

test("a root is an absolute path that says where it is", () => {
  expect(cleanRoot(" /srv//code/ ")).toBe("/srv/code");
  expect(cleanRoot("/")).toBe("/");
  for (const path of ["", "code", "~/code", "/a/../b", "/a\nb"])
    expect(cleanRoot(path)).toBeUndefined();
});

test("the command keeps the image and quotes what a shell would split", () => {
  expect(installCommand("/srv/it's here", "ghcr.io/x/cxz:v1@sha256:0a")).toBe(
    "cxz install --recreate --workspace-root '/srv/it'\\''s here' --image ghcr.io/x/cxz:v1@sha256:0a",
  );
});
