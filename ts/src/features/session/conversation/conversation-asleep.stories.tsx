import type { Meta, StoryObj } from "@storybook/react-vite";
import { ConversationAsleep } from "./conversation-asleep";

const meta = {
  title: "Conversation/Asleep",
  component: ConversationAsleep,
  decorators: [
    (Story) => (
      <div
        style={{ position: "relative", width: "min(600px, 90vw)", height: 320 }}
      >
        <Story />
      </div>
    ),
  ],
  args: { wake: () => new Promise(() => {}) },
} satisfies Meta<typeof ConversationAsleep>;
export default meta;
export const Asleep: StoryObj<typeof meta> = {};
export const Refused: StoryObj<typeof meta> = {
  args: {
    wake: () => Promise.reject(new Error("[unavailable] no node has room")),
  },
};
