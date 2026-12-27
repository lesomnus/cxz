#!/usr/bin/env node
// Run only on a disposable loopback hub. See docs/roster-probe.md.
// The ephemeral app key is read once, exercised without cookies, then revoked.
import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";

const { chromium } = createRequire(
  new URL("../../ts/package.json", import.meta.url),
)("playwright");
const {
  CXZ_PROBE_USER: alias,
  CXZ_PROBE_PASSWORD_FILE: file,
  CXZ_PROBE_HOLDER: holder,
} = process.env;
assert(
  alias && file && holder,
  "set CXZ_PROBE_USER, CXZ_PROBE_PASSWORD_FILE and CXZ_PROBE_HOLDER",
);
const password = readFileSync(file, "utf8").trimEnd();
assert(password.length > 0, "missing test password");
const hub = "https://127.0.0.1:17351";
const issuer = "http://127.0.0.1:4444";
const login = "http://127.0.0.1:8091";
const account = "http://localhost:8090";
const keyName = "probe-" + randomUUID().slice(0, 12);
const browser = await chromium.launch();
const context = await browser.newContext({
  ignoreHTTPSErrors: true,
  locale: "en-US",
});
context.setDefaultTimeout(20000);
const page = await context.newPage();
const program = await browser.newContext({ ignoreHTTPSErrors: true });
const origin = (p) => new URL(p.url()).origin;
let step = "opening the hub";

async function signInAt(p, expected) {
  await p.locator("input[name=alias]").waitFor();
  assert.equal(origin(p), expected);
  await p.locator("input[name=alias]").fill(alias);
  await p.locator("input[name=password]").fill(password);
  await p.locator("form button[type=submit]", { hasText: /sign in/i }).click();
}
async function signIn(remembered = false) {
  await page.goto(hub + "/auth/oidc/login");
  if (!remembered) await signInAt(page, login);
  await page.waitForURL((url) => url.origin === hub);
  assert.equal(
    (await page.evaluate(async () => (await fetch("/auth/status")).json())).id,
    holder,
  );
}
async function signOut() {
  const codes = await page.evaluate(async () => [
    (await fetch("/auth/logout", { method: "POST" })).status,
    (await fetch("/auth/status")).status,
  ]);
  assert.deepEqual(codes, [204, 401]);
}
async function signOutAtIssuer() {
  await page.goto(issuer + "/oauth2/sessions/logout?client_id=cxz");
  await page.getByRole("button", { name: /sign out/i }).click();
  await page.waitForURL(
    (u) => u.origin === login && u.pathname === "/signed-out",
  );
}
async function findKey() {
  return page.evaluate(async (name) => {
    const { tokens } = await (await fetch("/hub/tokens")).json();
    return tokens.find((t) => t.name === name);
  }, keyName);
}

try {
  step = "checking the subject, local logout and issuer logout";
  await signIn();
  await signOut();
  await signIn(true);
  await signOut();
  await signOutAtIssuer();
  await signIn();
  console.log(
    "Signed in three times as the same roster holder. Signing out at Hydra required a fresh password.",
  );

  step = "requesting an app key";
  await page.goto(hub + "/setting/connection");
  const section = page.getByRole("region", { name: "Access tokens" });
  await section.getByRole("button", { name: "New token" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Name").fill(keyName);
  await dialog
    .getByLabel("Allowed methods, one per line")
    .fill("/cxz.Hub/Nodes");
  await dialog.getByRole("button", { name: "Request approval" }).click();
  const link = dialog.getByRole("link");
  assert.equal(new URL(await link.getAttribute("href")).origin, account);

  step = "approving the requested methods at roster";
  const opened = context.waitForEvent("page");
  await link.click();
  const popup = await opened;
  await signInAt(popup, account);
  await popup.getByRole("button", { name: "look it up", exact: true }).click();
  await popup.getByText(keyName, { exact: true }).waitFor();
  await popup.getByRole("button", { name: "sign it in", exact: true }).click();
  const close = dialog.getByRole("button", { name: "Close", exact: true });
  await close.waitFor();
  const key = await dialog.locator("code").first().textContent();
  assert(key?.startsWith("rt_"));
  await close.click();

  step = "checking token scope";
  const entry = await findKey();
  assert(entry && !JSON.stringify(entry).includes(key));
  assert.deepEqual(entry.allow, ["/cxz.Hub/Nodes"]);
  const call = async (path) =>
    (
      await program.request.get(hub + path, {
        headers: { Authorization: "Bearer " + key },
        maxRedirects: 0,
      })
    ).status();
  assert.equal(await call("/hub/nodes"), 200);
  assert.equal(await call("/hub/updates"), 403);
  assert.equal(await call("/host/"), 403);
  console.log(
    "The app key can list nodes. The hub refused updates and host access.",
  );

  step = "revoking the key";
  const row = section.getByRole("row", { name: new RegExp(keyName) });
  await row.getByRole("button", { name: "Controls for " + keyName }).click();
  await page.getByRole("menuitem", { name: "Revoke" }).click();
  await dialog.getByRole("button", { name: "Revoke", exact: true }).click();
  await row.waitFor({ state: "detached" });
  assert.equal(await call("/hub/nodes"), 401);
  console.log("The revoked key was refused.");
} catch {
  // A browser error can include a login challenge or a key. Keep it off stdout.
  console.error("Roster probe failed while " + step + ".");
  process.exitCode = 1;
} finally {
  try {
    if (origin(page) === hub) {
      const entry = await findKey();
      if (entry) {
        const removed = await page.evaluate(
          async (id) =>
            (
              await fetch("/hub/tokens/" + encodeURIComponent(id), {
                method: "DELETE",
              })
            ).status,
          entry.id,
        );
        assert.equal(removed, 204);
      }
      await signOut();
      await signOutAtIssuer();
    }
  } catch {
    console.error(
      "Check the disposable account for " +
        keyName +
        " before discarding the fixture.",
    );
    process.exitCode = 1;
  }
  await browser.close();
}
