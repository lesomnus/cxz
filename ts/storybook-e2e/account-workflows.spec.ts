import { expect, test, type Locator, type Page } from "@playwright/test";

async function open(page: Page, story: string) {
  await page.goto(
    `/iframe.html?id=accounts-workflows--${story}&viewMode=story`,
  );
}
const loginPanel = (page: Page) =>
  page.getByRole("region", { name: "Provider login", exact: true });
async function expectLoginLinkToWrap(panel: Locator) {
  const link = panel.getByRole("link", {
    name: /^https:\/\/example\.invalid\/oauth\/authorize/,
  });
  await expect(link).toBeVisible();
  const layout = await link.evaluate((node: HTMLAnchorElement) => {
    const card = node.closest(".floating-card")!;
    const body = node.closest(".card-body")!;
    return {
      lines: node.getClientRects().length,
      overflow: Math.max(
        card.scrollWidth - card.clientWidth,
        body.scrollWidth - body.clientWidth,
      ),
      completeLink: node.href === node.textContent,
    };
  });
  expect(layout.lines).toBeGreaterThan(1);
  expect(layout.overflow).toBe(0);
  expect(layout.completeLink).toBe(true);
}

async function finishLogin(page: Page) {
  const panel = loginPanel(page);
  await expect(panel).toContainText("demo-code");
  await panel.getByLabel("Authentication code").fill("demo-code");
  await panel.getByRole("button", { name: "Submit code", exact: true }).click();
  await expect(panel).toHaveCount(0);
}

test("account creation uses the actual form and Reset clears its isolated state", async ({
  page,
}) => {
  await open(page, "add-account");
  await expect(
    page.getByText("No accounts yet.", { exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Add account", exact: true }).click();
  const form = page.getByRole("dialog", { name: "Add account", exact: true });
  const aliasInput = form.getByRole("textbox", { name: "Alias", exact: true });
  await expect(
    form.getByRole("group", { name: "Account details", exact: true }),
  ).toBeVisible();
  await expect
    .poll(() =>
      aliasInput.evaluate((node) => {
        const css = getComputedStyle(node);
        const label = node.ownerDocument.querySelector(
          `label[for="${node.id}"]`,
        )!;
        return {
          padding: css.padding,
          radius: css.borderRadius,
          border: css.borderWidth,
          labelInset:
            label.getBoundingClientRect().left -
            node.getBoundingClientRect().left,
        };
      }),
    )
    .toEqual({
      padding: "12px",
      radius: "10px",
      border: "0px",
      labelInset: 10,
    });
  const agent = form.getByRole("combobox", { name: "Agent", exact: true });
  await expect(agent.locator(".agent-brand-codex svg")).toBeVisible();
  expect((await agent.boundingBox())!.height).toBe(
    (await aliasInput.boundingBox())!.height,
  );
  await agent.click();
  await expect(
    form
      .getByRole("option", { name: "Codex", exact: true })
      .locator(".agent-brand-codex svg"),
  ).toBeVisible();
  await expect(
    form
      .getByRole("option", { name: "Claude", exact: true })
      .locator(".agent-brand-claude img"),
  ).toBeVisible();
  await expect(form.locator(".setting-menu")).toHaveCSS(
    "border-top-left-radius",
    "13px",
  );
  await page.keyboard.press("Escape");
  await aliasInput.fill("INVALID_ALIAS");
  await expect(
    form.getByRole("button", { name: "Confirm", exact: true }),
  ).toBeDisabled();
  await form
    .getByRole("textbox", { name: "Alias", exact: true })
    .fill("design");
  await form
    .getByRole("textbox", { name: "Display name", exact: true })
    .fill("Design account");
  await form.getByRole("button", { name: "Confirm", exact: true }).click();
  const card = page.getByRole("article", {
    name: "Design account",
    exact: true,
  });
  await expect(card).toContainText("Login required");
  await card.getByRole("button", { name: "Log in", exact: true }).click();
  await finishLogin(page);
  await expect(card.getByText("Signed in", { exact: true })).toBeVisible();
  await page
    .getByRole("button", { name: "Reset preview", exact: true })
    .click();
  await expect(
    page.getByText("No accounts yet.", { exact: true }),
  ).toBeVisible();
  await expect(card).toHaveCount(0);
});

for (const viewport of [
  { width: 1200, height: 900, fractional: false },
  { width: 390, height: 720, fractional: false },
  { width: 1200, height: 900, fractional: true },
]) {
  test(`agent selection stays on its trigger after changing and reopening at width ${viewport.width}${viewport.fractional ? " with fractional height" : ""}`, async ({
    page,
  }, info) => {
    await page.setViewportSize(viewport);
    await open(page, "add-account");
    await page
      .getByRole("button", { name: "Add account", exact: true })
      .click();
    const trigger = page.getByRole("combobox", { name: "Agent", exact: true });
    for (const [current, next] of [
      ["Codex", "Claude"],
      ["Claude", "Codex"],
      ["Codex", "Claude"],
      ["Claude", "Claude"],
    ]) {
      await expect(trigger).toHaveText(current);
      if (viewport.fractional && current === "Claude") {
        await page
          .getByRole("group", { name: "Account details", exact: true })
          .evaluate((node) =>
            node.style.setProperty(
              "--ui-form-control-padding-block",
              "11.875px",
            ),
          );
      }
      const box = (await trigger.boundingBox())!;
      await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
      await page.mouse.down();
      // Include a real held press, so the content has reached its pressed scale.
      await page.waitForTimeout(120);
      await page.mouse.up();
      const popup = page.locator(".setting-menu");
      const selected = popup.getByRole("option", {
        name: current,
        exact: true,
      });
      await expect(popup).toBeVisible();
      await expect(popup).toHaveAttribute("data-item-alignment", "selected");
      await expect(selected).toHaveAttribute("aria-selected", "true");
      await expect(selected).toBeFocused();
      await expect
        .poll(async () => {
          const a = (await trigger.boundingBox())!,
            b = (await selected.boundingBox())!;
          return Math.max(
            ...(["x", "y", "width", "height"] as const).map((key) =>
              Math.abs(a[key] - b[key]),
            ),
          );
        })
        .toBeLessThan(0.1);
      if (current === "Claude") {
        await page.screenshot({
          path: info.outputPath("claude-item-aligned.png"),
        });
      }
      await popup.getByRole("option", { name: next, exact: true }).click();
      await expect(popup).toHaveCount(0);
    }
  });
}

for (const zoom of [1, 1.25, 1.5]) {
  test(`Account Login preserves agent item alignment on repeated selections at CSS zoom ${zoom}`, async ({
    page,
  }, info) => {
    await page.setViewportSize({ width: 1600, height: 1000 });
    await open(page, "account-login");
    await page
      .getByRole("article", { name: "Work account", exact: true })
      .waitFor({ state: "attached" });
    await page.evaluate((zoom) => {
      document.body.style.zoom = String(zoom);
    }, zoom);
    await page
      .getByRole("button", { name: "Add account", exact: true })
      .click();
    const form = page.getByRole("dialog", { name: "Add account", exact: true });
    const trigger = form.getByRole("combobox", { name: "Agent", exact: true });
    for (const [current, next] of [
      ["Codex", "Claude"],
      ["Claude", "Codex"],
      ["Codex", "Claude"],
      ["Claude", "Claude"],
    ]) {
      await expect(trigger).toHaveText(current);
      await trigger.click();
      const popup = form.locator(".setting-menu");
      const selected = popup.getByRole("option", {
        name: current,
        exact: true,
      });
      await expect(popup).toHaveAttribute("data-item-alignment", "selected");
      await expect(selected).toBeFocused();
      await expect
        .poll(async () => {
          const a = (await trigger.boundingBox())!,
            b = (await selected.boundingBox())!;
          return Math.max(
            ...(["x", "y", "width", "height"] as const).map((key) =>
              Math.abs(a[key] - b[key]),
            ),
          );
        })
        .toBeLessThan(0.1);
      await expect(trigger.locator(".button-content")).toHaveCSS(
        "opacity",
        "0",
      );
      if (current === "Claude")
        await form.screenshot({
          path: info.outputPath("account-login-claude-aligned.png"),
        });
      await popup.getByRole("option", { name: next, exact: true }).click();
      await expect(popup).toHaveCount(0);
    }
  });
}

test("Account Login keeps both endpoint options aligned throughout a fractional zoom sweep", async ({
  page,
}) => {
  await page.setViewportSize({ width: 2000, height: 1400 });
  await open(page, "account-login");
  await page.getByRole("button", { name: "Add account", exact: true }).click();
  const trigger = page.getByRole("combobox", { name: "Agent", exact: true });
  await expect(trigger).toBeVisible();
  // Settle the unrelated modal entrance before changing its coordinate scale.
  await page
    .getByRole("dialog", { name: "Add account", exact: true })
    .evaluate(async (node) => {
      await Promise.all(
        node
          .getAnimations({ subtree: true })
          .map((animation) => animation.finished.catch(() => {})),
      );
    });
  const results = await trigger.evaluate(async (node) => {
    const trigger = node as HTMLButtonElement;
    const settle = () =>
      new Promise<void>((resolve) =>
        requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
      );
    const results: {
      zoom: number;
      value: string;
      alignment?: string;
      error: number;
    }[] = [];
    for (const zoom of [
      0.5, 0.67, 0.75, 0.8, 0.9, 1, 1.1, 1.2, 1.25, 1.33, 1.5,
    ]) {
      document.body.style.zoom = String(zoom);
      await settle();
      for (const [value, next] of [
        ["codex", "claude"],
        ["claude", "codex"],
      ]) {
        trigger.click();
        await settle();
        const popup = document.querySelector<HTMLElement>(".setting-menu")!;
        const selected = popup.querySelector<HTMLElement>(
          '[role="option"][aria-selected="true"]',
        )!;
        const a = trigger.getBoundingClientRect(),
          b = selected.getBoundingClientRect();
        results.push({
          zoom,
          value,
          alignment: popup.dataset.itemAlignment,
          error: Math.max(
            ...(["x", "y", "width", "height"] as const).map((key) =>
              Math.abs(a[key] - b[key]),
            ),
          ),
        });
        popup
          .querySelector<HTMLButtonElement>(`[data-option-value="${next}"]`)!
          .click();
        await settle();
      }
    }
    return results;
  });
  expect(results).toHaveLength(22);
  expect(
    results.filter(
      (result) => result.alignment !== "selected" || result.error >= 0.1,
    ),
  ).toEqual([]);
});

test("account login refreshes status and logout uses confirmation", async ({
  page,
}) => {
  await open(page, "account-login");
  const actionWidth = (await page
    .getByRole("button", { name: "Log in", exact: true })
    .boundingBox())!.width;
  await page.getByRole("button", { name: "Log in", exact: true }).click();
  const dialog = page.getByRole("dialog", {
    name: "Log in · work",
    exact: true,
  });
  await expect(dialog).toBeVisible();
  await expect(dialog.locator(".dialog-header")).toHaveText("Log in · work");
  await expect(
    dialog.locator(".dialog-body").getByLabel("Authentication code"),
  ).toBeFocused();
  await dialog.evaluate(async (node) => {
    await Promise.all(
      node
        .getAnimations({ subtree: true })
        .filter(
          (animation) => animation.effect?.getTiming().iterations !== Infinity,
        )
        .map((animation) => animation.finished.catch(() => {})),
    );
  });
  const fieldLayout = await dialog
    .getByLabel("Authentication code")
    .evaluate((input) => {
      const label = input.ownerDocument.querySelector(
        `label[for="${input.id}"]`,
      )!;
      const css = getComputedStyle(input);
      return {
        labelInset:
          label.getBoundingClientRect().left -
          input.getBoundingClientRect().left,
        radius: parseFloat(css.borderTopLeftRadius),
        insideScroll: !!input.closest('[data-scroll-area="viewport"]'),
      };
    });
  expect(fieldLayout.labelInset).toBe(fieldLayout.radius);
  expect(fieldLayout.insideScroll).toBe(false);
  await expect(dialog.locator(".dialog-footer").getByRole("button")).toHaveText(
    ["Submit code", "Cancel"],
  );
  await finishLogin(page);
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText("Signed in", { exact: true })).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Log in", exact: true }),
  ).toHaveCount(0);
  expect(
    (await page
      .getByRole("button", { name: "Log out", exact: true })
      .boundingBox())!.width,
  ).toBe(actionWidth);
  await page.getByRole("button", { name: "Log out", exact: true }).click();
  const confirmation = page.getByRole("dialog", {
    name: "Log out · Work account",
    exact: true,
  });
  await confirmation
    .getByRole("button", { name: "Cancel", exact: true })
    .click();
  await expect(page.getByText("Signed in", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Log out", exact: true }).click();
  await confirmation
    .getByRole("button", { name: "Log out", exact: true })
    .click();
  await expect(page.getByText("Login required", { exact: true })).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Log in", exact: true }),
  ).toBeEnabled();
});

test("account login modal preserves page layout, traps focus and cancels from Escape or the backdrop on mobile", async ({
  page,
}, testInfo) => {
  await page.setViewportSize({ width: 390, height: 760 });
  await open(page, "account-login");
  const trigger = page.getByRole("button", { name: "Log in", exact: true });
  await expect(trigger).toBeEnabled();
  await trigger.scrollIntoViewIfNeeded();
  const card = page.locator('[data-account="work"]');
  const before = await card.boundingBox();
  await trigger.click();
  const dialog = page.getByRole("dialog", {
    name: "Log in · work",
    exact: true,
  });
  await expect(dialog).toBeVisible();
  expect(await card.boundingBox()).toEqual(before);
  const code = dialog.getByLabel("Authentication code");
  await expect(code).toBeFocused();
  await page.keyboard.press("Shift+Tab");
  await expect(
    dialog.getByRole("button", { name: "Cancel", exact: true }),
  ).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(code).toBeFocused();
  await dialog.evaluate(async (node) => {
    await Promise.all(
      node
        .getAnimations({ subtree: true })
        .map((animation) => animation.finished.catch(() => {})),
    );
  });
  const bounds = (await dialog.boundingBox())!;
  expect(bounds.x).toBeGreaterThanOrEqual(0);
  expect(bounds.x + bounds.width).toBeLessThanOrEqual(390);
  expect(bounds.y).toBeGreaterThanOrEqual(0);
  expect(bounds.y + bounds.height).toBeLessThanOrEqual(760);
  await page.screenshot({
    path: testInfo.outputPath("account-login-modal-mobile.png"),
  });
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText("Login required", { exact: true })).toBeVisible();
  await trigger.click();
  await expect(dialog).toBeVisible();
  await page.mouse.click(1, 1);
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText("Login required", { exact: true })).toBeVisible();
  await trigger.click();
  await dialog.getByLabel("Authentication code").fill("demo-code");
  await expect(
    dialog.getByRole("button", { name: "Submit code", exact: true }),
  ).toBeEnabled();
  await dialog.getByLabel("Authentication code").press("Enter");
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText("Signed in", { exact: true })).toBeVisible();
});

for (const story of ["login-failure-and-retry", "login-connection-closed"]) {
  test(`${story} starts a fresh successful login after retry`, async ({
    page,
  }) => {
    await open(page, story);
    await page.getByRole("button", { name: "Log in", exact: true }).click();
    const panel = loginPanel(page);
    await expect(panel.getByRole("alert")).toBeVisible();
    await expect(
      page.getByRole("button", {
        name: "Log in",
        exact: true,
        includeHidden: true,
      }),
    ).toBeDisabled();
    await panel
      .getByRole("button", { name: "Retry login", exact: true })
      .click();
    await finishLogin(page);
    await expect(page.getByText("Signed in", { exact: true })).toBeVisible();
  });
}

test("account login keeps its frame and controls fixed through loading, errors and body scrolling", async ({
  page,
}, testInfo) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.clock.install();
  await open(page, "login-failure-and-retry");
  await page.getByRole("button", { name: "Log in", exact: true }).click();
  const dialog = page.getByRole("dialog", {
    name: "Log in · work",
    exact: true,
  });
  const geometry = () =>
    dialog.evaluate((node) => {
      const rect = (selector: string) =>
        node.querySelector(selector)!.getBoundingClientRect().toJSON();
      return {
        dialog: node.getBoundingClientRect().toJSON(),
        header: rect(".dialog-header"),
        body: rect(".dialog-body"),
        code: rect("input"),
        footer: rect(".dialog-footer"),
        submit: rect("button[type=submit]"),
      };
    });
  await expect(dialog).toBeVisible();
  const initial = await geometry();
  await page.clock.runFor(300);
  await expect(dialog).toContainText("demo-code");
  expect(await geometry()).toEqual(initial);
  await page.clock.runFor(400);
  await expect(dialog.getByRole("alert")).toBeVisible();
  await expect(
    dialog.getByRole("button", { name: "Retry login", exact: true }),
  ).toBeVisible();
  expect(await geometry()).toEqual(initial);
  await page.setViewportSize({ width: 390, height: 300 });
  await page.clock.runFor(100);
  const viewport = dialog.locator('[data-scroll-area="viewport"]');
  expect(
    await viewport.evaluate((node) => node.scrollHeight > node.clientHeight),
  ).toBe(true);
  const footer = (await dialog.locator(".dialog-footer").boundingBox())!;
  const code = dialog.getByLabel("Authentication code");
  await expect(code).toBeInViewport();
  const codeBeforeScroll = await code.boundingBox();
  await viewport.hover();
  await expect(
    dialog.getByRole("scrollbar", { name: "Login instructions", exact: true }),
  ).toBeVisible();
  await viewport.evaluate((node) => {
    node.scrollTop = node.scrollHeight;
  });
  await page.clock.runFor(50);
  expect(await dialog.locator(".dialog-footer").boundingBox()).toEqual(footer);
  expect(await code.boundingBox()).toEqual(codeBeforeScroll);
  const bounds = (await dialog.boundingBox())!;
  expect(bounds.y).toBeGreaterThanOrEqual(0);
  expect(bounds.y + bounds.height).toBeLessThanOrEqual(300);
  await page.screenshot({
    path: testInfo.outputPath("fixed-login-modal-short-viewport.png"),
  });
  await dialog.getByRole("button", { name: "Cancel", exact: true }).click();
});

for (const destination of ["conversation", "project"] as const) {
  test(`account session ${destination} buttons navigate to their own resource`, async ({
    page,
  }) => {
    const errors: string[] = [];
    page.on("pageerror", (error) => errors.push(error.message));
    await open(page, "signed-in-account");
    const table = page.getByRole("table", { name: "Sessions", exact: true });
    if (destination === "conversation") {
      const link = table.getByRole("link", {
        name: "Account login workflow seal",
        exact: true,
      });
      await expect(link).toHaveAttribute("href", "/session/seal");
      await link.click();
      await expect(
        page.getByRole("textbox", { name: "Message", exact: true }),
      ).toBeVisible();
    } else {
      const link = table.getByRole("link", {
        name: "Demo workspace workspace",
        exact: true,
      });
      await expect(link).toHaveAttribute("href", "/project/workspace");
      await link.focus();
      await page.keyboard.press("Enter");
      await expect(
        page.getByRole("main", { name: "Project workspace", exact: true }),
      ).toBeVisible();
      await expect(
        page.getByRole("combobox", { name: "Select project", exact: true }),
      ).toContainText("Demo workspace");
    }
    expect(errors).toEqual([]);
  });
}

test("account session row menus only contain lifecycle controls", async ({
  page,
}) => {
  await open(page, "signed-in-account");
  const table = page.getByRole("table", { name: "Sessions", exact: true });
  await table
    .getByRole("button", {
      name: "Controls for Account login workflow",
      exact: true,
    })
    .click();
  await expect(page.getByRole("menuitem")).toHaveText([
    "Stop",
    "Resume",
    "Restart",
    "Erase",
  ]);
  await expect(
    page.getByRole("menuitem", { name: "Resume", exact: true }),
  ).toBeDisabled();
  await expect(
    page.getByRole("menuitem", { name: "Open conversation", exact: true }),
  ).toHaveCount(0);
  await page.keyboard.press("Escape");
  await expect(table).toBeVisible();
});

test("canceling a submitted login cannot authenticate later", async ({
  page,
}) => {
  await page.clock.install();
  await open(page, "account-login");
  await page.getByRole("button", { name: "Log in", exact: true }).click();
  const panel = loginPanel(page);
  await panel.getByLabel("Authentication code").fill("demo-code");
  await panel.getByRole("button", { name: "Submit code", exact: true }).click();
  await panel.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(panel).toHaveCount(0);
  await page.clock.fastForward(1000);
  await page.getByRole("button", { name: "Log in", exact: true }).click();
  await loginPanel(page)
    .getByRole("button", { name: "Cancel", exact: true })
    .click();
  await expect(page.getByText("Login required", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Log in", exact: true }).click();
  await finishLogin(page);
  await expect(page.getByText("Signed in", { exact: true })).toBeVisible();
});

test("a newly created session opens its conversation before asking for scoped login", async ({
  page,
}) => {
  await open(page, "session-creation-requires-login");
  await page.getByRole("button", { name: "Add session", exact: true }).click();
  const form = page.getByRole("dialog", { name: "Add session", exact: true });
  await expect(
    form.getByRole("combobox", { name: "Project", exact: true }),
  ).toBeVisible();
  await expect(
    form.getByRole("textbox", { name: "Model", exact: true }),
  ).toHaveCount(0);
  await form.getByRole("combobox", { name: "Account", exact: true }).click();
  const account = form.getByRole("option", {
    name: "Claude work account work1",
    exact: true,
  });
  await expect(account.locator("small")).toHaveText("work1");
  await expect(account.locator("small")).toHaveCSS("font-size", "10px");
  await expect(account.locator("small")).toHaveCSS("margin", "0px");
  await account.click();
  await form
    .getByRole("textbox", { name: "Title", exact: true })
    .fill("Authenticated preview");
  await form.getByRole("button", { name: "Confirm", exact: true }).click();
  const message = page.getByRole("textbox", { name: "Message", exact: true });
  await expect(form).toHaveCount(0);
  await expect(message).toBeVisible();
  await expect(loginPanel(page)).toBeVisible();
  await expect(
    loginPanel(page).getByLabel("Authentication code"),
  ).toBeEnabled();
  await loginPanel(page)
    .getByRole("button", { name: "Cancel", exact: true })
    .click();
  await expect(loginPanel(page)).toHaveCount(0);
  await message.fill("Continue after setup.");
  const send = page.getByRole("button", { name: "Send", exact: true });
  await expect(send).toBeDisabled();
  await page.getByRole("button", { name: "Session menu", exact: true }).click();
  await page.getByRole("menuitem", { name: "Start", exact: true }).click();
  await finishLogin(page);
  await expect(send).toBeEnabled();
  await expect(message).toHaveValue("Continue after setup.");
  await expect(
    page.getByRole("button", { name: "Log in again", exact: true }),
  ).toHaveCount(0);
});

test("session account logos keep visible space from both names in the list and selected value", async ({
  page,
}) => {
  await open(page, "session-creation-requires-login");
  await page.getByRole("button", { name: "Add session", exact: true }).click();
  const form = page.getByRole("dialog", { name: "Add session", exact: true });
  const trigger = form.getByRole("combobox", { name: "Account", exact: true });
  const visibleGap = async (row: ReturnType<Page["locator"]>) =>
    row.evaluate((node) => {
      const logo = node.querySelector(".agent-brand :is(svg,img)")!;
      const name = node.querySelector(
        ".setting-match-label > span, .meta-value > span",
      )!;
      const range = document.createRange();
      range.selectNodeContents(name);
      const glyph = range.getBoundingClientRect();
      return glyph.left - logo.getBoundingClientRect().right;
    });
  for (const [agent, name] of [
    ["claude", "Claude work account work1"],
    ["codex", "Codex work account code1"],
  ]) {
    await trigger.click();
    const option = form.getByRole("option", { name, exact: true });
    await expect(option.locator(`.agent-brand-${agent}`)).toBeVisible();
    await expect.poll(() => visibleGap(option)).toBeGreaterThanOrEqual(7.5);
    await option.click();
    await expect.poll(() => visibleGap(trigger)).toBeGreaterThanOrEqual(7.5);
    const anchor = (await trigger.locator(".meta-value").boundingBox())!;
    await trigger.click();
    await expect.poll(() => visibleGap(option)).toBeGreaterThanOrEqual(7.5);
    const aligned = (await option
      .locator(".setting-match-label")
      .boundingBox())!;
    expect(Math.abs(anchor.x - aligned.x)).toBeLessThan(1);
    await option.click();
  }
  await form.getByRole("button", { name: "Confirm", exact: true }).click();
  await expect(form).toHaveCount(0);
  await expect(
    page.getByRole("textbox", { name: "Message", exact: true }),
  ).toBeVisible();
});

test("sending discovers expired OAuth and login resumes without replaying the input", async ({
  page,
}) => {
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  await open(page, "conversation-requires-login");
  const input = page.getByRole("textbox", { name: "Message", exact: true });
  await expect(input).toHaveValue(
    "Review the workspace and suggest the next step.",
  );
  await page.getByRole("button", { name: "Send", exact: true }).click();
  const login = page.getByRole("button", { name: "Log in again", exact: true });
  await login.click();
  await expectLoginLinkToWrap(loginPanel(page));
  await finishLogin(page);
  await expect(login).toHaveCount(0);
  await expect(page.locator("article.input")).toHaveCount(1);
  await input.fill("Continue after login.");
  await page.getByRole("button", { name: "Send", exact: true }).click();
  await expect(
    page.getByText(/Login is complete\. This response/),
  ).toBeVisible();
  expect(errors).toEqual([]);
});

test("an expired session keeps its recovery notice when login is canceled on mobile", async ({
  page,
}, testInfo) => {
  await page.setViewportSize({ width: 390, height: 800 });
  await open(page, "expired-session");
  const login = page.getByRole("button", { name: "Log in again", exact: true });
  await login.click();
  const panel = loginPanel(page);
  await expect(panel).toBeVisible();
  const card = page.getByRole("dialog", {
    name: "Claude account login",
    exact: true,
  });
  await expect(card).toHaveAttribute("data-entered", "true");
  await expectLoginLinkToWrap(panel);
  await card.evaluate(async (node) => {
    await Promise.all(
      node
        .getAnimations({ subtree: true })
        .filter(
          (animation) => animation.effect?.getTiming().iterations !== Infinity,
        )
        .map((animation) => animation.finished.catch(() => {})),
    );
  });
  const bounds = (await card.boundingBox())!;
  const composer = (await page.locator(".composer-wrapper").boundingBox())!;
  const gap = await card.evaluate((node) =>
    parseFloat(getComputedStyle(node).bottom),
  );
  expect(bounds.x).toBeCloseTo(composer.x, 0);
  expect(bounds.width).toBeCloseTo(composer.width, 0);
  expect(bounds.y + bounds.height).toBeCloseTo(composer.y - gap, 0);
  await page.screenshot({
    path: testInfo.outputPath("mobile-session-login.png"),
  });
  await panel.getByRole("button", { name: "Cancel", exact: true }).click();
  await expect(panel).toHaveCount(0);
  await expect(login).toBeVisible();
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);
});

// The notice belongs to one session's conversation, and is laid out against
// the conversation's own width rather than the pane's. It was a flex child of
// the whole pane with nothing bounding it, so on a wide window an error about
// one session addressed the entire screen.
test("the expired-session notice is laid out against the conversation", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, "expired-session");
  const notice = page
    .getByRole("status")
    .filter({ hasText: "authentication expired" });
  await expect(notice).toBeVisible();
  const measured = await notice.evaluate((node) => {
    const pane = node.closest("main.conversation")!.getBoundingClientRect();
    const box = node.getBoundingClientRect();
    return {
      width: box.width,
      pane: pane.width,
      leading: box.left - pane.left,
      trailing: pane.right - box.right,
    };
  });
  // The conversation's width, not the window's.
  expect(measured.width).toBeLessThanOrEqual(600);
  expect(measured.pane - measured.width).toBeGreaterThan(400);
  // And centred in it, as the error notice beside it is.
  expect(Math.abs(measured.leading - measured.trailing)).toBeLessThan(1);
  // The request and the button that answers it sit on one row rather than the
  // button being pushed under the text by a width it no longer has.
  const rows = await notice.evaluate((node) => {
    const text = [...node.childNodes].find(
      (child) => child instanceof Text && child.textContent!.trim(),
    )!;
    const range = document.createRange();
    range.selectNodeContents(text);
    const glyph = range.getBoundingClientRect();
    const button = node.querySelector("button")!.getBoundingClientRect();
    return {
      centers: Math.abs(
        (glyph.top + glyph.bottom) / 2 - (button.top + button.bottom) / 2,
      ),
      order: button.left - glyph.right,
    };
  });
  expect(rows.centers).toBeLessThan(2);
  expect(rows.order).toBeGreaterThan(0);
});

test("a Claude account's token is replaced, and given up for a login for each session", async ({
  page,
}) => {
  await open(page, "claude-account-token");
  const authentication = page.getByRole("region", {
    name: "Authentication",
    exact: true,
  });
  await expect(authentication).toContainText("Token set, added on");
  await authentication
    .getByRole("button", { name: "Replace token", exact: true })
    .click();
  const panel = loginPanel(page);
  const token = panel.getByLabel("Token", { exact: true });
  await expect(token).toHaveAttribute("type", "password");
  await token.fill("demo-code");
  await panel.getByRole("button", { name: "Save token", exact: true }).click();
  await expect(panel).toHaveCount(0);

  await page
    .getByRole("button", { name: "Log in for each session", exact: true })
    .click();
  const confirm = page.getByRole("dialog", { name: "Log in for each session" });
  await expect(confirm).toContainText(
    "The token kept for this account is removed",
  );
  await confirm
    .getByRole("button", { name: "Change login", exact: true })
    .click();
  await expect(confirm).toHaveCount(0);
  await expect(authentication).toContainText("Login belongs to each session.");
  await expect(
    page.getByRole("button", { name: "Log in once for the account" }),
  ).toBeVisible();
});

test("a new Claude account logs in once unless it is set to each session", async ({
  page,
}) => {
  for (const [choice, backend] of [
    [undefined, "brokered-access-token"],
    ["For each session", "project-local-oauth"],
  ] as const) {
    await open(page, "add-account");
    await page
      .getByRole("button", { name: "Add account", exact: true })
      .click();
    const form = page.getByRole("dialog", { name: "Add account", exact: true });
    await form.getByRole("combobox", { name: "Agent", exact: true }).click();
    await page.getByRole("option", { name: "Claude", exact: true }).click();
    const login = form.getByRole("combobox", { name: "Login", exact: true });
    await expect(login).toContainText("Once for the account");
    if (choice) {
      await login.click();
      await page.getByRole("option", { name: choice, exact: true }).click();
    }
    await form
      .getByRole("textbox", { name: "Alias", exact: true })
      .fill("claude-work");
    await form.getByRole("button", { name: "Confirm", exact: true }).click();
    await expect(form).toHaveCount(0);
    await expect(page.getByText(backend, { exact: true })).toBeVisible();
  }
});
