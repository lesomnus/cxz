import { expect, test, type Page } from "@playwright/test";

const story = (name: string) =>
  `/iframe.html?id=pages-projects--${name}&viewMode=story`;
const information = (page: Page) =>
  page.getByRole("region", { name: "Information", exact: true });
const dialog = (page: Page, name: string) =>
  page.getByRole("dialog", { name, exact: true });

test("Effective configuration shows the merged files read-only", async ({
  page,
}) => {
  await page.goto(story("default"));
  await information(page)
    .getByRole("button", { name: "Effective configuration", exact: true })
    .click();
  const view = dialog(page, "Effective configuration");
  const files = view.getByRole("combobox", { name: "Files", exact: true });
  await expect(files).toHaveText("compose/resolved.yaml");
  await expect(view.locator(".view-lines")).toContainText("CXZ_STATE");
  await expect(view).toContainText("the values that actually take effect");
  await files.click();
  await page
    .getByRole("option", { name: "source/devcontainer.json", exact: true })
    .click();
  await expect(view).toContainText(
    "/host/workspace/.devcontainer/devcontainer.json",
  );
  const editor = view.getByRole("textbox", {
    name: "source/devcontainer.json",
  });
  await editor.press("x");
  await expect(view.locator(".view-lines")).not.toContainText("x{");
  await view.getByRole("button", { name: "Close", exact: true }).click();
  await expect(view).toHaveCount(0);
});

test("Change configuration says what is lost and recreates with the chosen file", async ({
  page,
}, info) => {
  await page.goto(story("default"));
  const change = information(page).getByRole("button", {
    name: "Change configuration",
    exact: true,
  });
  await change.click();
  const form = dialog(page, "Change configuration");
  const recreate = form.getByRole("button", {
    name: "Recreate container",
    exact: true,
  });
  // The project already uses this file.
  await expect(recreate).toBeDisabled();
  await expect(form).toContainText("Lost: running work");
  await expect(
    form.getByRole("button", { name: "Cancel", exact: true }),
  ).toBeFocused();
  await form
    .getByRole("combobox", { name: "Files in the workspace", exact: true })
    .click();
  await expect(page.getByRole("option")).toHaveText([
    ".devcontainer/devcontainer.json",
    ".devcontainer/gpu/devcontainer.json",
  ]);
  await page
    .getByRole("option", { name: ".devcontainer/gpu/devcontainer.json" })
    .click();
  await expect(
    form.getByRole("textbox", { name: "Devcontainer configuration" }),
  ).toHaveValue(".devcontainer/gpu/devcontainer.json");
  await page.screenshot({ path: info.outputPath("change.png") });
  await recreate.click();
  await expect(form).toHaveCount(0);
  await expect(information(page)).toContainText(
    ".devcontainer/gpu/devcontainer.json",
  );
  await expect(change).toBeFocused();
});

test("a chosen configuration that needs trust asks before it starts", async ({
  page,
}) => {
  await page.goto(story("configuration-trust"));
  const change = information(page).getByRole("button", {
    name: "Change configuration",
    exact: true,
  });
  const form = dialog(page, "Change configuration");
  const trust = dialog(page, "Trust configuration");
  const path = form.getByRole("textbox", {
    name: "Devcontainer configuration",
  });
  await change.click();
  await path.fill(".devcontainer/gpu/devcontainer.json");
  await form
    .getByRole("button", { name: "Recreate container", exact: true })
    .click();
  await expect(trust).toContainText(
    '"/services/dev/privileged": privileged container requested',
  );
  await expect(trust).toContainText("The previous container has been removed.");
  await trust.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(trust).toHaveCount(0);
  // Refused, so the project keeps the configuration it had and is stopped.
  await expect(information(page)).not.toContainText("gpu/devcontainer.json");
  await change.click();
  await expect(form).toContainText("This project has no container.");
  await path.fill(".devcontainer/gpu/devcontainer.json");
  await form
    .getByRole("button", { name: "Start with this file", exact: true })
    .click();
  await trust
    .getByRole("button", { name: "Trust and start", exact: true })
    .click();
  await expect(trust).toHaveCount(0);
  await expect(information(page)).toContainText("gpu/devcontainer.json");
});

test("a Kubernetes project offers neither", async ({ page }) => {
  await page.goto(story("kubernetes-configuration"));
  await expect(information(page)).toContainText(
    "Set when a Kubernetes project is added.",
  );
  await expect(
    information(page).getByRole("button", { name: /configuration/i }),
  ).toHaveCount(0);
});
