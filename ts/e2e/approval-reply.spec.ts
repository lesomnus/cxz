import { expect, test, type Page } from "@playwright/test";

type Reply = { allow?: boolean; answersJson?: string; requestId: string };

const unknown =
  "Delivery to the agent could not be confirmed. Inspect the conversation before sending it again.";

/** Opens a conversation with one request pending and records what answers it. */
async function openPending(
  page: Page,
  text: string,
  payload: object,
  { status = "accepted", resolved = false, agent = "codex" } = {},
) {
  const request = {
    seq: "3",
    runId: "run",
    kind: "approval",
    text,
    requestId: "request",
    payload: Buffer.from(JSON.stringify(payload)).toString("base64"),
  };
  await page.request.post("/auth/login", {
    headers: { Origin: "https://127.0.0.1:18081" },
    data: { token: "a".repeat(32) },
  });
  await page.route("**/cxz.SessionService/Get", async (route) => {
    const response = await route.fetch();
    const json = await response.json();
    json.agent = agent;
    json.status = {
      runId: "run",
      state: "waiting_input",
      lastSeq: "3",
      pending: [request],
    };
    await route.fulfill({ response, json });
  });
  await page.route("**/cxz.SessionService/Transcript", (route) =>
    route.fulfill({ json: { snapshotSeq: "3", events: [request] } }),
  );
  const replies: Reply[] = [];
  // As the supervisor does, the journal settles the request before delivery.
  await page.route("**/cxz.SessionService/History", (route) =>
    route.fulfill({
      json:
        replies.length && resolved
          ? {
              events: [
                {
                  seq: "4",
                  runId: "run",
                  requestId: "request",
                  kind: "approval_resolved",
                  text: "allowed",
                },
              ],
            }
          : {},
    }),
  );
  // Nothing but the reply itself may settle the request here.
  await page.route("**/cxz.SessionService/Events", () => {});
  await page.route("**/cxz.SessionService/Reply", async (route) => {
    const reply = route.request().postDataJSON();
    replies.push(reply);
    await route.fulfill({
      json: { clientId: reply.clientId, status },
    });
  });
  await page.goto("/session/demo-chat");
  return replies;
}

const urlRequest = {
  id: "mcp-1",
  method: "mcpServer/elicitation/request",
  params: {
    threadId: "thread",
    serverName: "external",
    mode: "url",
    message: "Login",
    url: "https://example.com/auth",
    elicitationId: "id",
  },
};

const formRequest = (requestedSchema: object) => ({
  id: "mcp-1",
  method: "mcpServer/elicitation/request",
  params: {
    threadId: "thread",
    serverName: "cxz_memory",
    mode: "form",
    message: "Allow memory_list?",
    requestedSchema,
  },
});
const unsupported =
  "This request form is not supported in the web client yet. Complete it in the TUI.";

for (const { name, title, text, payload, reply } of [
  {
    name: "Allow",
    title: "accepts an MCP URL request by naming the choice",
    text: "mcpServer/elicitation/request",
    payload: urlRequest,
    // TestCodexElicitationAcceptsWebReply holds the server to the same text.
    reply: {
      allow: true,
      answersJson: '{"cxz:action":{"selected":["Accept"]}}',
    },
  },
  {
    name: "Deny",
    title: "declines an MCP URL request without an answer",
    text: "mcpServer/elicitation/request",
    payload: urlRequest,
    reply: { allow: false, answersJson: "" },
  },
  {
    name: "Allow",
    title: "accepts an MCP form without fields by naming the choice",
    text: "mcpServer/elicitation/request",
    payload: formRequest({ type: "object", properties: {} }),
    // TestCodexElicitationAcceptsWebReply holds the server to the same text.
    reply: {
      allow: true,
      answersJson: '{"cxz:action":{"selected":["Accept"]}}',
    },
  },
  {
    name: "Deny",
    title: "declines an MCP form without fields without an answer",
    text: "mcpServer/elicitation/request",
    payload: formRequest({ type: "object", properties: {} }),
    reply: { allow: false, answersJson: "" },
  },
  {
    name: "Allow",
    title: "sends no answer for an ordinary approval",
    text: "item/commandExecution/requestApproval",
    payload: { params: { command: "git status" } },
    reply: { allow: true, answersJson: "" },
  },
]) {
  test(`${name} ${title}`, async ({ page }) => {
    const replies = await openPending(page, text, payload);
    await page.getByRole("button", { name, exact: true }).click();
    await expect(page.locator("[data-approval-controls]")).toHaveAttribute(
      "data-pending-count",
      "0",
    );
    expect(replies).toHaveLength(1);
    // Connect's JSON leaves out a field that has its default value.
    expect({ allow: false, answersJson: "", ...replies[0] }).toMatchObject({
      requestId: "request",
      ...reply,
    });
  });
}

for (const { title, schema } of [
  {
    title: "an optional field",
    schema: { type: "object", properties: { note: { type: "string" } } },
  },
  {
    title: "only a required name",
    schema: { type: "object", properties: {}, required: ["note"] },
  },
]) {
  test(`an MCP form with ${title} is left to the TUI`, async ({ page }) => {
    await openPending(
      page,
      "mcpServer/elicitation/request",
      formRequest(schema),
    );
    await expect(
      page.getByRole("button", { name: "Deny", exact: true }),
    ).toBeEnabled();
    await expect(
      page.getByRole("button", { name: "Allow", exact: true }),
    ).toBeDisabled();
    await page.locator("[data-approval-controls]").hover();
    await expect(page.getByText(unsupported, { exact: true })).toBeVisible();
  });
}

const question = {
  input: {
    questions: [
      {
        question: "Which environment?",
        options: [{ label: "Development" }, { label: "Production" }],
      },
    ],
  },
};

for (const resolved of [true, false]) {
  test(`an answer of unknown delivery warns and ${resolved ? "follows the journal" : "keeps a request the journal still has"}`, async ({
    page,
  }) => {
    const replies = await openPending(page, "AskUserQuestion", question, {
      status: "delivery_unknown",
      resolved,
      agent: "claude",
    });
    const card = page.getByRole("region", { name: "Question", exact: true });
    const choice = card.getByRole("radio", { name: "Development" });
    await choice.check();
    await card.getByRole("button", { name: "Submit", exact: true }).click();
    await expect(
      page.getByRole("alert").filter({ hasText: unknown }),
    ).toBeVisible();
    if (resolved) await expect(card).toHaveCount(0);
    else {
      await expect(choice).toBeEnabled();
      await expect(choice).toBeChecked();
    }
    expect(replies).toHaveLength(1);
  });
}

test("an accepted answer settles the question without a warning", async ({
  page,
}) => {
  const replies = await openPending(page, "AskUserQuestion", question, {
    agent: "claude",
  });
  const card = page.getByRole("region", { name: "Question", exact: true });
  await card.getByRole("radio", { name: "Development" }).check();
  await card.getByRole("button", { name: "Submit", exact: true }).click();
  await expect(card).toHaveCount(0);
  await expect(
    page.getByRole("alert").filter({ hasText: unknown }),
  ).toHaveCount(0);
  expect(replies).toHaveLength(1);
});

for (const { status, warning } of [
  { status: "delivery_unknown", warning: unknown },
  { status: "rejected", warning: "Provider rejected the interrupt" },
  { status: "accepted", warning: "" },
]) {
  test(`an interrupt whose delivery is ${status} ${warning ? "warns" : "says nothing"}`, async ({
    page,
  }) => {
    await openPending(page, "AskUserQuestion", question, { agent: "claude" });
    let interrupts = 0;
    await page.route("**/cxz.SessionService/Interrupt", (route) => {
      interrupts++;
      return route.fulfill({
        json: { clientId: route.request().postDataJSON().clientId, status },
      });
    });
    const stop = page.getByRole("button", {
      name: "Stop response",
      exact: true,
    });
    await stop.click();
    await expect(stop).toHaveAttribute("data-armed", "true");
    await stop.click();
    await expect.poll(() => interrupts).toBe(1);
    await expect(stop).toBeEnabled();
    const alert = page.getByRole("alert");
    if (warning) await expect(alert.filter({ hasText: warning })).toBeVisible();
    else await expect(alert).toHaveCount(0);
    expect(interrupts).toBe(1);
  });
}

for (const { status, draft, warning } of [
  { status: "delivery_unknown", draft: "Is this sent?", warning: unknown },
  { status: "accepted", draft: "", warning: "" },
  { status: "queued", draft: "", warning: "" },
  {
    status: "rejected",
    draft: "Is this sent?",
    warning: "Provider rejected the input",
  },
  {
    status: "lost",
    draft: "Is this sent?",
    warning: "The result may be unknown after a disconnect",
  },
]) {
  test(`a message whose delivery is ${status} ${draft ? "keeps" : "clears"} its draft`, async ({
    page,
  }) => {
    await page.request.post("/auth/login", {
      headers: { Origin: "https://127.0.0.1:18081" },
      data: { token: "a".repeat(32) },
    });
    let sends = 0;
    await page.route("**/cxz.SessionService/Send", (route) => {
      sends++;
      return route.fulfill(
        status === "lost"
          ? {
              status: 503,
              json: { code: "unavailable", message: "Response lost" },
            }
          : {
              json: {
                clientId: route.request().postDataJSON().clientId,
                status,
              },
            },
      );
    });
    await page.goto("/session/demo-chat");
    await expect(page.locator(".conversation")).toHaveAttribute(
      "aria-description",
      /Live/,
    );
    const input = page.getByRole("textbox", { name: "Message", exact: true });
    await input.fill("Is this sent?");
    await page.getByRole("button", { name: "Send", exact: true }).click();
    const alert = page.getByRole("alert");
    if (warning) await expect(alert.filter({ hasText: warning })).toBeVisible();
    await expect(input).toHaveValue(draft);
    if (!warning) await expect(alert).toHaveCount(0);
    expect(sends).toBe(1);
  });
}
