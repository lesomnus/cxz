import type { Meta, StoryObj } from "@storybook/react-vite";
import { AccountWorkflows } from "./account-workflows";

const meta = {
  title: "Accounts/Workflows",
  component: AccountWorkflows,
  parameters: {
    layout: "fullscreen",
    docs: {
      description: {
        component:
          "Interactive account workflows using the real Accounts page, Add account/Add session forms, LoginPanel and Conversation. Account cards use a bounded two-column layout: the left column groups metadata and the compact session table; the right column groups authentication and conversation usage. The authentication row places Log in/Log out first, then status, a remaining-quota display with a vertical gauge and reset countdown, and Erase last. Erase opens a confirmation modal before deleting the account and its sessions. Names and smaller aliases are stacked in one navigation button opening the conversation. The Project column links to the owning project dashboard. Simple state indicators replace state text; agent logos, inline editing and the redundant account column are omitted. Row menus contain lifecycle controls only. Metadata and usage values each use paired fields. Very narrow panes stack the groups. Every story owns an isolated in-memory RPC fixture and a scoped login socket; no Manager, provider connection or real credentials are used. Enter demo-code to finish a login. Reset preview clears accounts, authentication, drafts and pending requests in this example.",
      },
    },
  },
  args: { scenario: "add", loginOutcome: "success" },
  argTypes: {
    scenario: {
      control: "select",
      options: [
        "add",
        "login",
        "signed-in",
        "token",
        "create-session",
        "send",
        "expired",
      ],
    },
    loginOutcome: {
      control: "select",
      options: ["success", "fail-once", "disconnect-once"],
    },
  },
} satisfies Meta<typeof AccountWorkflows>;
export default meta;
type Story = StoryObj<typeof meta>;

export const AddAccount: Story = {
  parameters: {
    docs: {
      description: {
        story:
          "Start with an empty account list. Use Add account, select Codex or Claude, enter an alias and display name, then Confirm. Both log in once for the account by default; a Claude account can be set to log in for each session instead. Duplicate aliases show the actual form's error state.",
      },
    },
  },
};
export const AccountLogin: Story = {
  args: { scenario: "login" },
  parameters: {
    docs: {
      description: {
        story:
          "The account initially requires login. Click Log in to open the shared modal, submit demo-code and watch the actual account status switch to Signed in. The modal reserves its height before instructions arrive. ScrollArea contains only instructions and errors; the shared Form/FormField code input stays outside the viewport. The header, code field and footer stay in place as content loads or scrolls. Cancel, Escape or clicking the backdrop closes the modal and leaves it signed out. The page layout stays in place. Log out opens the common confirmation dialog and removes the simulated saved login.",
      },
    },
  },
};
export const LoginFailureAndRetry: Story = {
  args: { scenario: "login", loginOutcome: "fail-once" },
  parameters: {
    docs: {
      description: {
        story:
          "The first login attempt returns a provider error. Retry login starts a fresh attempt; demo-code completes it. Entering any other code also shows the retryable error path. Cancel never marks the account signed in.",
      },
    },
  },
};
export const LoginConnectionClosed: Story = {
  args: { scenario: "login", loginOutcome: "disconnect-once" },
  parameters: {
    docs: {
      description: {
        story:
          "The first login connection closes before completion. The panel shows the real disconnect error and Retry login starts a working connection.",
      },
    },
  },
};
export const SignedInAccount: Story = {
  args: { scenario: "signed-in" },
  parameters: {
    docs: {
      description: {
        story:
          "Inspect a signed-in account with usage and an associated session. The compact authentication row starts with a fixed-width Log in/Log out action, followed by status, the remaining-quota gauge and reset countdown and Erase. Quota uses the most constrained latest provider-reported window from linked session metadata; unreported or expired values show a dash. Log out requires confirmation. Cancel keeps the saved login; confirming switches the action back to Log in. Session-scoped accounts display only an explanation.",
      },
    },
  },
};
export const ClaudeAccountToken: Story = {
  args: { scenario: "token" },
  parameters: {
    docs: {
      description: {
        story:
          "A Claude account that keeps one token made with claude setup-token. It says only that the token is set and when it was added. Replace token opens the login with a hidden Token field; submit demo-code. Log in for each session explains what changes before it removes the token, and Log in once for the account goes back.",
      },
    },
  },
};
export const SessionCreationRequiresLogin: Story = {
  args: { scenario: "create-session" },
  parameters: {
    docs: {
      description: {
        story:
          "Click Add session, choose the Claude work account and Confirm. Add stores the session and opens its conversation. The first Start returns PROJECT_LOGIN_REQUIRED and opens the login card in that conversation. Submitting demo-code starts the same session. Cancel leaves the conversation open so you can choose Start again.",
      },
    },
  },
};
export const ConversationRequiresLogin: Story = {
  args: { scenario: "send" },
  parameters: {
    docs: {
      description: {
        story:
          "Send the prefilled message. The simulated provider accepts it but fails the turn because OAuth expired, just as a live Claude session can. Use Log in again, submit demo-code and the session resumes. The accepted prompt is not replayed automatically: send another message to receive the local successful response.",
      },
    },
  },
};
export const ExpiredSession: Story = {
  args: { scenario: "expired" },
  parameters: {
    docs: {
      description: {
        story:
          "Log in again opens the Claude login card above the composer. It shows a long sample authorization URL that wraps inside the card. Enter demo-code to resume the session. Use the loginOutcome control to inspect recovery failures.",
      },
    },
  },
};
