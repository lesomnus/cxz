import { matchesResource } from "#src/shared/navigation/resource-route.ts";
import { useMemo, useState, type PropsWithChildren } from "react";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { createWorkspaceRouter, useWorkspaceRoute } from "#src/app/router.tsx";
import { SessionTreeGroup } from "./session-tree";
import { ResourcePanel } from "#src/shared/components/resource-panel.tsx";
import { project, storySession } from "#src/storybook/fixtures.ts";
import "#src/storybook/preview.css";

const defaultStates: string[] = [];

function SessionPanel({
  count = 3,
  loading = false,
  expanded = true,
  collapsible = true,
  unread = false,
  error = false,
  background = false,
  states = defaultStates,
}: {
  count?: number;
  loading?: boolean;
  expanded?: boolean;
  collapsible?: boolean;
  unread?: boolean;
  error?: boolean;
  background?: boolean;
  states?: string[];
}) {
  const router = useMemo(
    () =>
      createWorkspaceRouter(
        {
          shell: ({ children }: PropsWithChildren) => <>{children}</>,
          view: () => (
            <SessionList
              count={count}
              loading={loading}
              expanded={expanded}
              collapsible={collapsible}
              unread={unread}
              error={error}
              background={background}
              states={states}
            />
          ),
        },
        createMemoryHistory({
          initialEntries: ["/session/session-0"],
        }),
      ),
    [count, loading, expanded, collapsible, unread, error, background, states],
  );
  return <RouterProvider router={router} />;
}
function SessionList({
  count,
  loading,
  expanded,
  collapsible,
  unread,
  error,
  background,
  states,
}: Required<Parameters<typeof SessionPanel>[0]>) {
  const route = useWorkspaceRoute();
  const [open, setOpen] = useState(expanded);
  const items = useMemo(
    () =>
      Array.from({ length: count }, (_, index) => {
        const session = storySession(index);
        if (states[index]) session.status!.state = states[index]!;
        return session;
      }),
    [count, states],
  );
  return (
    <ResourcePanel
      title="Sessions"
      className="storybook-panel"
      unreadSelector='[data-unread="true"]'
    >
      <div className="session-tree">
        <SessionTreeGroup
          project={project}
          collapsible={collapsible}
          items={items}
          loading={loading}
          selected={
            items.find((s) => matchesResource(s, route.session))?.runtimeId ??
            route.session
          }
          unread={
            unread
              ? new Set(
                  items
                    .filter((s) => !matchesResource(s, route.session))
                    .map((s) => s.runtimeId),
                )
              : undefined
          }
          errors={
            error
              ? new Set(
                  [items[1]?.runtimeId].filter((id): id is string => !!id),
                )
              : undefined
          }
          background={
            background ? new Set(items.map((s) => s.runtimeId)) : undefined
          }
          open={open}
          toggle={() => setOpen((value) => !value)}
        />
      </div>
    </ResourcePanel>
  );
}
const meta = {
  title: "Sessions/Panel",
  component: SessionPanel,
  tags: ["autodocs"],
  args: { count: 3, loading: false, expanded: true },
  parameters: {
    docs: {
      description: {
        component:
          "Real project/session rows and panel scrolling, with a memory router. Sessions requiring Resume (stopped, interrupted or failed) have a dimmed identity and an empty activity indicator slot, preserving row alignment. Unread errors remain visible. Idle sessions are ready for input and stay bright. Working dots share the toolbar's green, cyan and violet palette. Session UUID and run ID seed their color order and initial phase, preserving the appearance across reloads and remounts without synchronizing different sessions. A new run reseeds the appearance; ordinary status updates and renames do not. The dots grow in their accent color, gradually return to the foreground color, then shrink. Select a session to check highlighting and logo/title/alias press motion. Collapse the project to hide all sessions except the current one. The long-list story exposes hover-only scrollbar handles and edge fades.",
      },
    },
  },
} satisfies Meta<typeof SessionPanel>;
export default meta;
type Story = StoryObj<typeof meta>;
export const Default: Story = {};
export const LongList: Story = { args: { count: 24 } };
export const WorkingPhases: Story = {
  args: { count: 8, states: Array(8).fill("working") },
  parameters: {
    docs: {
      description: {
        story:
          "Several sessions start working together but use independent seeded phases and color orders. Collapse/reopen the project or reload the story to reproduce each session's initial phase and palette.",
      },
    },
  },
};
export const Collapsed: Story = { args: { expanded: false } };
export const Empty: Story = { args: { count: 0 } };
export const Loading: Story = { args: { count: 0, loading: true } };
export const UnreadCompleted: Story = { args: { unread: true } };

export const ErrorBeforeCompletion: Story = {
  args: { count: 4, unread: true, error: true },
};

export const BackgroundOnly: Story = { args: { background: true } };
export const BackgroundWithUnread: Story = {
  args: { background: true, unread: true },
};

export const LifecycleStates: Story = {
  args: {
    count: 5,
    states: ["stopped", "interrupted", "failed", "idle", "working"],
    background: true,
    unread: true,
    error: true,
  },
};

export const UnreadBeyondScroll: Story = { args: { count: 24, unread: true } };

export const CollapseDisabled: Story = {
  args: { expanded: false, collapsible: false },
  parameters: {
    docs: {
      description: {
        story:
          "Project headings stay readable and all sessions remain visible when project collapsing is disabled in the panel options.",
      },
    },
  },
};
