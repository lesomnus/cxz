import { expect, test, type Page } from "@playwright/test";

async function open(page: Page, story: string) {
  await page.goto(`/iframe.html?id=pages-settings--${story}&viewMode=story`);
  const topic = page.locator('[data-settings-topic="installation"]');
  await expect(topic).toBeVisible();
  return {
    topic,
    engine: topic.getByRole("region", { name: "Docker engine", exact: true }),
  };
}

test("the installation topic fits its panel and names a newer saved image", async ({
  page,
}, testInfo) => {
  const { topic, engine } = await open(page, "installation");
  await expect(
    page
      .getByRole("navigation", { name: "Settings topics" })
      .getByRole("button", { name: "Installation", exact: true }),
  ).toHaveAttribute("aria-current", "location");
  await expect(engine).toContainText("Image after a restart");
  await topic.screenshot({ path: testInfo.outputPath("installation.png") });
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(engine).toBeVisible();
  expect(
    await topic.evaluate((node) => node.scrollWidth - node.clientWidth),
  ).toBeLessThanOrEqual(0);
  await topic.screenshot({ path: testInfo.outputPath("narrow.png") });
});

test("a default model is kept and can be removed without a model list", async ({
  page,
}) => {
  const { topic } = await open(page, "installation");
  const codex = topic
    .getByRole("region", { name: "New sessions", exact: true })
    .locator('[data-model-default="codex"]');
  const model = codex.getByRole("combobox", {
    name: "Default model for Codex",
    exact: true,
  });
  // No name for it where the account's models cannot be read.
  await expect(codex.getByRole("status")).toHaveText(
    "Model choices are unavailable for this account.",
  );
  await expect(model).toHaveText("demo-model");
  await model.click();
  await page.getByRole("option", { name: "Provider default" }).click();
  await expect(model).toHaveText("Provider default");
  await expect(model).toBeEnabled();
});

test("an engine that is off cannot be started from the web", async ({
  page,
}) => {
  const { engine } = await open(page, "installation-engine-off");
  await expect(engine).toContainText("turned off in the settings of its host");
  await expect(
    engine.getByRole("button", { name: "Start", exact: true }),
  ).toBeDisabled();
});

test("Kubernetes and a refused member get an explanation, not an error", async ({
  page,
}) => {
  const kubernetes = await open(page, "installation-kubernetes");
  await expect(kubernetes.engine).toContainText("Not available here");
  await expect(kubernetes.topic.getByRole("alert")).toHaveCount(0);
  const forbidden = await open(page, "installation-forbidden");
  await expect(forbidden.topic).toContainText("Only an administrator");
  await expect(forbidden.topic.getByRole("alert")).toHaveCount(0);
});

test("an installation that answers late does not move a reader who went on", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  const { topic } = await open(page, "installation-arrives-late");
  const topics = page.getByRole("navigation", { name: "Settings topics" });
  const go = (name: string) =>
    topics.getByRole("button", { name, exact: true });
  await go("Editor").click();
  await expect(go("Editor")).toHaveAttribute("aria-current", "location");
  // As the scrollbar's thumb does: no gesture reaches the viewport itself.
  await page
    .locator("#settings-form .panel-scroll-content")
    .first()
    .evaluate((node) => {
      node.scrollTop = node.scrollHeight;
    });
  await expect(go("Connections")).toHaveAttribute("aria-current", "location");
  await expect(topic).toContainText("cxz self-update apply --server");
  await expect(topic).toContainText("Running · healthy");
  await expect(go("Connections")).toHaveAttribute("aria-current", "location");
  await expect(
    page.locator('[data-settings-topic="connections"]'),
  ).toBeInViewport();
});
