import { expect, type Page } from "@playwright/test";
import { test } from "../test-support/signed-in.ts";

type SlowDownload = {
  send: (reply: { totalSize?: string; bytes?: number }) => void;
  end: () => void;
  aborted: boolean;
};
declare global {
  interface Window {
    slowDownload?: SlowDownload;
  }
}

test.use({
  viewport: { width: 1440, height: 1000 },
  isMobile: false,
  hasTouch: false,
});

// Answer /download with a stream the test feeds, so that a transfer can be
// looked at halfway. Everything else still goes to the fixture.
async function slowTransfers(page: Page) {
  await page.addInitScript(() => {
    const originalFetch = window.fetch.bind(window);
    window.fetch = async (input, init) => {
      const url = input instanceof Request ? input.url : String(input);
      if (!url.endsWith("/cxz.ProjectService/Download"))
        return originalFetch(input, init);
      const signal =
        init?.signal ?? (input instanceof Request ? input.signal : null);
      const body = new ReadableStream<Uint8Array>({
        start(controller) {
          const frame = (flags: number, value: unknown) => {
            const json = new TextEncoder().encode(JSON.stringify(value));
            const out = new Uint8Array(5 + json.length);
            out[0] = flags;
            new DataView(out.buffer).setUint32(1, json.length);
            out.set(json, 5);
            controller.enqueue(out);
          };
          const transfer: SlowDownload = {
            aborted: false,
            send: ({ totalSize, bytes = 0 }) =>
              frame(0, { totalSize, data: btoa("x".repeat(bytes)) }),
            end: () => {
              frame(2, {});
              controller.close();
            },
          };
          window.slowDownload = transfer;
          signal?.addEventListener("abort", () => {
            transfer.aborted = true;
            try {
              controller.error(new DOMException("Aborted", "AbortError"));
            } catch {
              // Already closed.
            }
          });
        },
      });
      return new Response(body, {
        headers: { "Content-Type": "application/connect+json" },
      });
    };
  });
}

async function start(page: Page) {
  await slowTransfers(page);
  await page.goto("/session/session");
  const input = page.getByRole("textbox", { name: "Message", exact: true });
  await input.fill("/download /workspace/big.bin ");
  await input.press("Control+Enter");
  await page.waitForFunction(() => !!window.slowDownload);
  return {
    input,
    status: page.getByRole("region", { name: "File download", exact: true }),
  };
}
const send = (page: Page, reply: Parameters<SlowDownload["send"]>[0]) =>
  page.evaluate((reply) => window.slowDownload!.send(reply), reply);

test("a running download shows its progress, then saves the file", async ({
  page,
}) => {
  const { input, status } = await start(page);
  await expect(status).toContainText("Preparing…");
  await send(page, { totalSize: String(4 * 1024 * 1024) });
  await expect(status).toContainText("0 B / 4.0 MiB");
  await send(page, { bytes: 1024 * 1024 });
  await expect(status).toContainText("big.bin · 025%");
  await expect(status).toContainText("1.0 MiB / 4.0 MiB");
  // Only the composer waits for the file, not the session's other controls.
  await expect(input).toHaveAttribute("readonly");
  await page.getByRole("button", { name: "Session menu", exact: true }).click();
  await expect(
    page.getByRole("menuitem", { name: "Insert secret", exact: true }),
  ).toBeEnabled();
  await page.keyboard.press("Escape");
  const saved = page.waitForEvent("download");
  await send(page, { bytes: 3 * 1024 * 1024 });
  await page.evaluate(() => window.slowDownload!.end());
  expect((await saved).suggestedFilename()).toBe("big.bin");
  await expect(status).toHaveCount(0);
  await expect(input).toHaveValue("");
});

test("cancelling a download ends its request and offers no file", async ({
  page,
}) => {
  let saved = 0;
  page.on("download", () => saved++);
  const { input, status } = await start(page);
  await send(page, { totalSize: "2048" });
  await send(page, { bytes: 1024 });
  await status
    .getByRole("button", { name: "Cancel download", exact: true })
    .click();
  await expect(status).toHaveCount(0);
  expect(await page.evaluate(() => window.slowDownload!.aborted)).toBe(true);
  // The command stays for another try, and a cancellation is not an error.
  await expect(input).toHaveValue("/download /workspace/big.bin ");
  await expect(input).not.toHaveAttribute("readonly");
  await expect(page.locator(".conversation [role=alert]")).toHaveCount(0);
  expect(saved).toBe(0);
});
