import { defineConfig, devices } from "@playwright/test";
// Chromium unless asked for another, to run a spec on `firefox` or `webkit`.
const engine = process.env.CXZ_BROWSER as "firefox" | "webkit" | undefined;
export default defineConfig({
  testDir: "e2e",
  workers: 1,
  retries: process.env.CI ? 1 : 0,
  // See playwright.sandbox.config.ts for why one worker, and why a generous
  // deadline rather than a tight one.
  expect: { timeout: 15000 },
  use: {
    ...devices["iPhone 13"],
    defaultBrowserType: "chromium",
    ...(engine && { browserName: engine, isMobile: false, hasTouch: false }),
    baseURL: "https://127.0.0.1:18081",
    ignoreHTTPSErrors: true,
  },
  webServer: {
    command:
      "cd .. && CXZ_WEB_FIXTURE=1 TMPDIR=/tmp go test ./internal/webui -run TestBrowserFixture -count=1 -v -timeout 11m",
    url: "https://127.0.0.1:18081",
    ignoreHTTPSErrors: true,
    timeout: 120000,
  },
  reporter: "list",
});
