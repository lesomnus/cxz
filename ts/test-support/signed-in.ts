import { expect, test as base } from "@playwright/test";

// The TLS fixture serves the entire suite. Disposing a browser context drops
// its cookie but leaves the session counting towards the gateway's limit.
export const test = base.extend({
  page: async ({ page, baseURL }, use) => {
    const headers = { Origin: new URL(baseURL!).origin };
    const login = await page.request.post("/auth/login", {
      headers,
      data: { token: "a".repeat(32) },
    });
    await expect(login).toBeOK();
    try {
      await use(page);
    } finally {
      const logout = await page.request.post("/auth/logout", { headers });
      await expect(logout).toBeOK();
    }
  },
});
