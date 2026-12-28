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
  await expect(trust.getByRole("listitem")).toContainText("Privileges");
  await expect(trust).toContainText("Lost: running work");
  await trust.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(trust).toHaveCount(0);
  // Not trusted, so the project keeps the configuration and the container.
  await expect(information(page)).not.toContainText("gpu/devcontainer.json");
  await change.click();
  await path.fill(".devcontainer/gpu/devcontainer.json");
  await form
    .getByRole("button", { name: "Recreate container", exact: true })
    .click();
  await trust
    .getByRole("button", { name: "Trust and start", exact: true })
    .click();
  await expect(trust).toHaveCount(0);
  await expect(information(page)).toContainText("gpu/devcontainer.json");
});

test("a Kubernetes project shows and changes its CPU and memory alone", async ({
  page,
}, info) => {
  await page.goto(story("kubernetes-configuration"));
  await expect(information(page)).toContainText(
    "Only its CPU and memory can be changed.",
  );
  await expect(
    information(page).getByRole("button", { name: /configuration/i }),
  ).toHaveCount(0);
  const table = information(page).getByRole("table", {
    name: "CPU and memory",
    exact: true,
  });
  const row = (name: string) =>
    table.getByRole("row").filter({
      has: page.getByRole("rowheader", { name, exact: true }),
    });
  await expect(row("CPU request").getByRole("cell")).toHaveText([
    "Inherited",
    "500m",
    "500mfrom the installation",
    "500m",
  ]);
  await expect(row("Memory request")).toContainText("from PodTemplate size");
  await expect(row("CPU limit")).toContainText("from LimitRange");
  await expect(row("Memory limit").getByRole("cell")).toHaveText([
    "8Gi",
    "4Gi",
    "8Gifrom the project",
    "4Gi",
  ]);
  await expect(information(page)).toContainText(
    "The pod keeps other values until it is made again",
  );
  await page.screenshot({ path: info.outputPath("resources.png") });

  const change = information(page).getByRole("button", {
    name: "Change CPU and memory",
    exact: true,
  });
  await change.click();
  const form = dialog(page, "Change CPU and memory");
  const save = form.getByRole("button", { name: "Save", exact: true });
  await expect(save).toBeDisabled();
  const cpu = form.getByRole("textbox", { name: "CPU request", exact: true });
  const memory = form.getByRole("textbox", {
    name: "Memory request",
    exact: true,
  });
  await expect(cpu).toBeDisabled();
  await form
    .getByRole("group", { name: "Requests", exact: true })
    .getByText("The project's own", { exact: true })
    .click();
  // It starts from what it had.
  await expect(cpu).toHaveValue("500m");
  await cpu.fill("2");
  await memory.fill("2GB");
  await page.screenshot({ path: info.outputPath("change.png") });
  await save.click();
  await expect(form.getByRole("alert")).toContainText(
    "is not a Kubernetes quantity",
  );
  await memory.fill("");
  await save.click();
  await expect(form).toHaveCount(0);
  await expect(row("CPU request").getByRole("cell").first()).toHaveText("2");
  await expect(change).toBeFocused();

  await change.click();
  await form
    .getByRole("group", { name: "Limits", exact: true })
    .getByText("The installation's", { exact: true })
    .click();
  await expect(
    form.getByRole("textbox", { name: "Memory limit", exact: true }),
  ).toHaveValue("4Gi");
  await save.click();
  await expect(form).toHaveCount(0);
  await expect(row("Memory limit").getByRole("cell").first()).toHaveText(
    "Inherited",
  );
});

test("a stopped Kubernetes project has no pod to compare with", async ({
  page,
}) => {
  await page.goto(story("kubernetes-configuration-stopped"));
  await expect(information(page)).toContainText("There is no pod now.");
});
