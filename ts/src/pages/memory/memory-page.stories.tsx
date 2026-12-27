import { useEffect, useState } from "react";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { userEvent, within } from "storybook/test";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import { RouteLink } from "#src/shared/navigation/route-link.tsx";
import { ResourceIcon } from "#src/shared/navigation/resource-icon.tsx";
import { useWorkspaceRoute, createWorkspaceRouter } from "#src/app/router.tsx";
import { memoryFixture } from "#src/storybook/memory-fixture.ts";
import { memoryLocation } from "#src/shared/navigation/resource-route.ts";
import { projectId } from "#src/shared/api/project-id.ts";
import { resourceHandle } from "#src/shared/navigation/resource-route.ts";
import { MemoryPage } from "./memory-page";

// Keep a minimal application navigation link beside the isolated page so its
// document-to-collection flow also works in Storybook.
function MemoryNavigation() {
  const { memoryProject } = useWorkspaceRoute();
  if (!memoryProject) return null;
  return (
    <nav
      aria-label="Resource navigation"
      style={{ position: "absolute", top: 8, left: 0, zIndex: 1 }}
    >
      <RouteLink
        {...memoryLocation(memoryProject)}
        variant="toolbar"
        aria-label="Memory"
        aria-current="page"
        style={{ width: 20, minHeight: 24, padding: 0 }}
      >
        <ResourceIcon kind="memory" />
      </RouteLink>
    </nav>
  );
}

function Preview({
  empty = false,
  fail = false,
  loading = false,
  noSessions = false,
  conflict = false,
  repeatedTitles = false,
  cards = false,
  document = false,
  readDelay = 0,
  readLoading = false,
  cacheControls = false,
  revisionCount = 1,
  missingPreviousRevision = false,
  diffFailOnce = false,
  longParagraphChange = false,
  projectIcons = false,
} = {}) {
  const [f] = useState(() => {
    const f = memoryFixture({
      empty,
      fail,
      delay: loading ? 60000 : 0,
      conflict,
      repeatedTitles,
      cards,
      readDelay,
      readLoading,
      revisionCount,
      missingPreviousRevision,
      diffFailOnce,
      longParagraphChange,
    });
    if (projectIcons)
      f.projects.forEach((project, index) => {
        project.labels.icon = index % 2 ? "rocket" : "leaf";
      });
    return f;
  });
  useEffect(() => () => f.dispose(), [f]);
  const [router] = useState(() => {
    const router = createWorkspaceRouter(
      {
        shell: ({ children }) => (
          <div
            style={{
              display: "grid",
              height: "100vh",
              gridTemplateColumns: "0 minmax(0, 1fr)",
            }}
          >
            <MemoryNavigation />
            {cacheControls && (
              <button
                type="button"
                style={{ position: "absolute", top: 8, right: 8, zIndex: 10 }}
                onClick={async () => {
                  const memory = f.memories[0];
                  await f.c.memories.patch({
                    ref: {
                      key: { case: "id", value: memory.id },
                      project: {
                        key: { case: "id", value: memory.project!.id },
                      },
                    },
                    content:
                      "# Updated remotely\n\nAnother session changed this document.",
                    baseRevision: memory.revision,
                    dateUpdated: memory.dateUpdated,
                  });
                }}
              >
                Update document on server
              </button>
            )}
            {children}
          </div>
        ),
        view: () => (
          <MemoryPage
            c={f.c}
            projects={f.projects}
            sessions={noSessions ? [] : f.sessions}
          />
        ),
      },
      createMemoryHistory(),
    );
    const first = f.memories
      .filter((m) => projectId(m.project) === projectId(f.projects[0]))
      .sort(
        (a, b) =>
          Number(b.dateUpdated!.seconds - a.dateUpdated!.seconds) ||
          b.dateUpdated!.nanos - a.dateUpdated!.nanos,
      )[0];
    router.history.replace(
      router.buildLocation(
        memoryLocation(
          f.projects[0]!,
          document && first ? resourceHandle(first) : undefined,
        ),
      ).href,
    );
    return router;
  });
  return <RouterProvider router={router} />;
}
const meta = {
  title: "Pages/Memory",
  component: Preview,
  parameters: {
    layout: "fullscreen",
    docs: {
      description: {
        component:
          "The collection and document use the same horizontal page transition as Projects and Tasks, below a fixed toolbar. The collection keeps its scroll position and session filter, refreshes after document edits, and stays inert behind the detail. Returning reverses the slide; rapid re-entry starts with saved content. Reduced-motion preferences disable the transition.",
      },
    },
  },
} satisfies Meta<typeof Preview>;
export default meta;
type Story = StoryObj<typeof meta>;
export const Default: Story = {};
export const Search: Story = {
  parameters: {
    docs: {
      description: {
        story:
          "Use the toolbar search button or Shift+F to search cached memory titles, aliases, descriptions and labels within the selected project/session. The FindBar shares conversation search's options, highlighted matches and keyboard navigation. Results open documents without dismissing the overlay. Clicking outside dismisses it without interrupting the clicked control; Escape/Close search restores focus. Reopening preserves the query. Markdown bodies are not fetched for this local catalog search.",
      },
    },
  },
  play: async ({ canvasElement }) => {
    const canvas = within(canvasElement);
    await userEvent.click(
      await canvas.findByRole("button", {
        name: "Search memories",
      }),
    );
    await userEvent.type(
      await canvas.findByRole("searchbox", {
        name: "Search memories",
      }),
      "notes",
    );
  },
};
export const ProjectIcons: Story = { args: { projectIcons: true } };
export const Document: Story = {
  args: { document: true },
  parameters: {
    docs: {
      description: {
        story:
          "Opens the full Memory detail page directly. The shared information panel places the inline-editable title alone above four equal-width Project, Session, Created and Updated fields. Project and Session omit visible labels. Erase, Copy and Reload remain grouped beside the information panel. The revision selector itself looks like a panel and fills only the space beneath the actions, without increasing the information row’s height. Narrow layouts put the selector beside the actions. The Markdown preview follows below. Copy writes the raw displayed body to the clipboard; it does not open an editor or create a document.",
      },
    },
  },
};
export const RevisionHistory: Story = {
  args: { document: true, revisionCount: 4 },
  parameters: {
    docs: {
      description: {
        story:
          "Select a retained revision to read its Markdown body, or choose Changes to compare it with its immediate predecessor. Comparisons load on demand; revision changes keep the chosen preview mode. Copy always uses the full displayed body. The revision selector shows its number and date on the left, with compact UTF-8 byte additions/removals and relative age on the right. Counts cover changed text ranges within paragraphs. It shares the action buttons’ corner radius and uses only the remaining height. First revisions show Created; missing counts stay unknown. Latest follows the current document while title and resource dates stay current.",
      },
    },
  },
};
export const DocumentLoading: Story = {
  args: { document: true, readLoading: true },
  parameters: {
    docs: {
      description: {
        story:
          "Opens the same detail route with no cached Read answer. The document Read stays pending so the unloaded metadata and content can be inspected without a timer completing. Leaving the story cancels the fixture request. Document shows the loaded state; Loading shows the collection loading state.",
      },
    },
  },
};
export const MissingPreviousRevision: Story = {
  args: { document: true, revisionCount: 4, missingPreviousRevision: true },
  parameters: {
    docs: {
      description: {
        story:
          "Choose Changes. The server returns full text because the predecessor was not retained; the UI explains the missing comparison instead of treating the full body as a diff.",
      },
    },
  },
};
export const LongParagraphChanges: Story = {
  args: { document: true, revisionCount: 2, longParagraphChange: true },
  parameters: {
    docs: {
      description: {
        story:
          "Choose Changes. A real long-paragraph edit emphasizes the changed phrases while unchanged text stays neutral. The comparison wraps within its viewport and scrolls to the first edited phrase.",
      },
    },
  },
};
export const ComparisonRetry: Story = {
  args: { document: true, revisionCount: 4, diffFailOnce: true },
  parameters: {
    docs: {
      description: {
        story:
          "Choose Changes to see an attended read failure. Retry changes succeeds while preserving the selected body, metadata and revision.",
      },
    },
  },
};
export const Empty: Story = { args: { empty: true } };
export const Unavailable: Story = { args: { fail: true } };
export const Loading: Story = { args: { loading: true } };
export const NoSessions: Story = { args: { noSessions: true } };
export const RevisionConflict: Story = { args: { conflict: true } };

export const RepeatedTitles: Story = { args: { repeatedTitles: true } };

export const CardGrid: Story = { args: { cards: true } };

export const CachedDocument: Story = {
  args: { readDelay: 1000, cacheControls: true },
  parameters: {
    docs: {
      description: {
        story:
          "The full Read RPC is deliberately delayed. Open a document, return to the collection, then reopen it: Payday renders its cached answer immediately and revalidates behind it. Update the server document before reopening to verify that an inline title draft survives background refresh and its save preserves the newer Markdown body. This query cache is connection memory; this story does not enable an IndexedDB mirror.",
      },
    },
  },
};
