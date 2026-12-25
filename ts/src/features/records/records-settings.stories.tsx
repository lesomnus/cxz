import { useState } from "react";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { Code, ConnectError } from "@connectrpc/connect";
import { screen, userEvent, within } from "storybook/test";
import { LocaleProvider } from "#src/shared/i18n/i18n-react.tsx";
import { projectFixture } from "#src/storybook/project-fixture.ts";
import { recordsFixture } from "#src/storybook/records-fixture.ts";
import { RecordsSettings } from "./records-settings";

type Scenario = "ready" | "loading" | "unavailable" | "refused" | "older";

function Preview({ scenario = "ready" }: { scenario?: Scenario }) {
  const [c] = useState(() => {
    const { c } = projectFixture(false, false, 0);
    recordsFixture(c);
    const { retention } = c.installation;
    if (scenario === "loading")
      c.installation.retention = () => new Promise(() => {});
    if (scenario === "unavailable")
      c.installation.retention = async () => {
        throw new ConnectError("The Manager is not reachable.", Code.Internal);
      };
    if (scenario === "older")
      c.installation.retention = async (...request) => ({
        ...(await retention(...request)),
        effective: [],
      });
    if (scenario === "refused")
      c.installation.saveRetention = async () => {
        throw new ConnectError("The disk is full.", Code.Internal);
      };
    return c;
  });
  return (
    <LocaleProvider>
      <RecordsSettings c={c} />
    </LocaleProvider>
  );
}

const meta = {
  title: "Features/Session records",
  component: Preview,
  tags: ["autodocs"],
  parameters: {
    docs: {
      description: {
        component:
          "Limits per kind of record. A change is confirmed before it is saved, and the result names each project that did not take it.",
      },
    },
  },
} satisfies Meta<typeof Preview>;
export default meta;
type Story = StoryObj<typeof meta>;

const change: Story["play"] = async ({ canvasElement }) => {
  await userEvent.click(
    await within(canvasElement).findByRole("combobox", {
      name: "Limit of File changes",
    }),
  );
  await userEvent.click(await screen.findByRole("option", { name: "4 MiB" }));
  await userEvent.click(await screen.findByRole("button", { name: "Change" }));
};

export const Default: Story = {};
export const Loading: Story = { args: { scenario: "loading" } };
/** One project's runtime is too old for the limits. */
export const PartlyApplied: Story = { play: change };
export const ReadFailed: Story = { args: { scenario: "unavailable" } };
/** The dialog stays with what went wrong, for another try. */
export const SaveFailed: Story = {
  args: { scenario: "refused" },
  play: change,
};
export const OlderManager: Story = { args: { scenario: "older" } };
