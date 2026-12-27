import type { Meta, StoryObj } from "@storybook/react-vite";
import { expect, userEvent, within } from "storybook/test";
import type { NodeUpdate } from "#src/shared/api/hub-updates.ts";
import { UpdatesSection } from "./updates-section";

const day = 24 * 60 * 60 * 1000;
const at = (ms: number) => new Date(Date.now() + ms).toISOString();
const alice = { id: "alice", email: "alice@example.com" };
const running = { version: "v1.2.0" };
const available = { version: "v1.3.0" };
const dates = {
  target: "latest",
  from: "v1.2.0",
  to: "v1.3.0",
  date_created: at(-60_000),
  date_expires: at(day),
  date_updated: at(-10_000),
};
const node = (
  name: string,
  status?: Partial<NodeUpdate["status"]>,
  rest: Partial<NodeUpdate> = {},
): NodeUpdate => ({
  id: name,
  name,
  state: "attached",
  owner: alice,
  status: status && {
    running,
    mode: "hub",
    channel: "stable",
    available,
    ...status,
  },
  date_seen: at(-5_000),
  ...rest,
});

const nodes: NodeUpdate[] = [
  node("ready", { outdated: [{ revision: "a", projects: 2 }] }),
  node(
    "in-a-turn",
    {},
    {
      update: { ...dates, id: "1", state: "waiting", turns: 2, code: "turns" },
    },
  ),
  node(
    "being-updated",
    {},
    {
      update: { ...dates, id: "2", state: "applying" },
    },
  ),
  node(
    "away",
    {},
    {
      state: "detached",
      update: { ...dates, id: "3", batch: "all", state: "pending" },
    },
  ),
  node(
    "done",
    { running: available, available: undefined },
    {
      update: {
        ...dates,
        id: "4",
        state: "succeeded",
        date_finished: at(-3_600_000),
      },
    },
  ),
  node(
    "put-back",
    {},
    {
      update: {
        ...dates,
        id: "5",
        state: "failed",
        code: "rolled_back",
        reason: "the previous version was put back: it did not start",
        date_finished: at(-3_600_000),
      },
    },
  ),
  node("by-itself", { mode: "self", refuses: "not_consented" }),
  node("kept", { refuses: "pinned", pin: "v1.2.0" }),
  node("old", { mode: "", refuses: "too_old", available: undefined }),
  node("cluster", { mode: "manual", refuses: "deployment" }),
  node("new", undefined),
  node("theirs", {}, { owner: { id: "bob", email: "bob@example.com" } }),
];

/** The hub's answers, for as long as the story is there. */
function answering(list: NodeUpdate[]) {
  const real = window.fetch;
  window.fetch = async (input, init) => {
    const url = String(input instanceof Request ? input.url : input);
    if (!url.includes("/hub/updates")) return real(input, init);
    if (init?.method === "POST")
      return Response.json(
        {
          updates: [],
          left_out: [{ id: "old", name: "old", code: "too_old" }],
        },
        { status: 201 },
      );
    if (init?.method === "DELETE") return new Response(null, { status: 202 });
    return Response.json({ nodes: list });
  };
  return () => {
    window.fetch = real;
  };
}

const meta = {
  title: "Hub/Updates of nodes",
  component: UpdatesSection,
  args: { user: { ...alice, name: "Alice", admin: true } },
  beforeEach: () => answering(nodes),
} satisfies Meta<typeof UpdatesSection>;
export default meta;
type Story = StoryObj<typeof meta>;

export const Nodes: Story = {
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement);
    const table = await canvas.findByRole("table");
    const row = (name: string) =>
      within(table).getByRole("row", { name: new RegExp(`^${name}`) });
    await expect(row("in-a-turn")).toHaveTextContent("waiting for 2 turns");
    await expect(row("away")).toHaveTextContent("once it attaches");
    await expect(row("put-back")).toHaveTextContent("it did not start");
    await expect(row("old")).toHaveTextContent("too old to be updated");
    await expect(row("cluster")).toHaveTextContent("Managed by its deployment");
    for (const name of ["old", "cluster", "kept", "by-itself", "new"])
      await expect(within(row(name)).queryByRole("button")).toBeNull();
  },
};

export const StartingAll: Story = {
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement);
    await userEvent.click(
      await canvas.findByRole("button", { name: "Update all of mine" }),
    );
    const dialog = await within(document.body).findByRole("dialog");
    await expect(dialog).toHaveTextContent("none after one that fails");
    await userEvent.click(
      within(dialog).getByRole("button", { name: "Update" }),
    );
    await expect(await canvas.findByText(/^old:/)).toHaveTextContent(
      "too old to be updated from the hub",
    );
  },
};
