import { expect, test, type Page } from "@playwright/test";

type Reply = { allow?: boolean; answersJson?: string; requestId: string };

/** Opens a conversation with one request pending and records what answers it. */
async function openPending(page: Page, text: string, payload: object) {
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
    json.agent = "codex";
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
  await page.route("**/cxz.SessionService/History", (route) =>
    route.fulfill({ json: {} }),
  );
  // Nothing but the reply itself may settle the request here.
  await page.route("**/cxz.SessionService/Events", () => {});
  const replies: Reply[] = [];
  await page.route("**/cxz.SessionService/Reply", async (route) => {
    const reply = route.request().postDataJSON();
    replies.push(reply);
    await route.fulfill({
      json: { clientId: reply.clientId, status: "accepted" },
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
