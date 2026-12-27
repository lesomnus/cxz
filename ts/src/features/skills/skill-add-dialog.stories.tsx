import { create } from "@bufbuild/protobuf";
import { Button } from "@lesomnus/nox";
import type { Meta, StoryObj } from "@storybook/react-vite";
import { useState } from "react";
import { SkillInspectionSchema } from "#gen/cxz/skill_svc_pb";
import { SkillAddDialog } from "./skill-add-dialog";

const digest = (letter: string) => `sha256:${letter.repeat(64)}`;
const from = {
  name: "deploy",
  url: "https://example.com/skills.tar.gz",
  path: "skills/deploy",
  digest: digest("a"),
};
const answer = (found: string) => async () =>
  create(SkillInspectionSchema, {
    source: { body: { case: "ref", value: { digest: found } } },
    skills: [{ path: from.path, name: from.name }],
    chosen: {
      path: from.path,
      name: from.name,
      desc: "Ships a release to the production cluster",
      files: [
        { path: "SKILL.md", size: 512n },
        { path: "scripts/run.sh", size: 64n, executable: true },
      ],
    },
  });

const meta = {
  title: "Settings/Skills/Add or update",
  component: SkillAddDialog,
  parameters: {
    docs: {
      description: {
        component:
          "Adds a skill from a folder, files or an archive. For one that came from a URL it reads that URL again as it opens, and shows whether another archive is there now. Nothing is stored before it is confirmed.",
      },
    },
  },
  args: {
    has: (name) => name === from.name,
    store: async () => {},
    inspect: answer(digest("b")),
    fetches: true,
    from,
    replaceNote: (name) =>
      `${name} is in the library already. This replaces it whole.`,
    enabledHint: "Its name and description then reach every session here.",
    close: () => {},
  },
  render: function Interactive(args) {
    const [open, setOpen] = useState(true);
    return (
      <>
        <Button onClick={() => setOpen(true)}>Open dialog</Button>
        {open && <SkillAddDialog {...args} close={() => setOpen(false)} />}
      </>
    );
  },
} satisfies Meta<typeof SkillAddDialog>;
export default meta;
type Story = StoryObj<typeof meta>;
export const Add: Story = { args: { from: undefined } };
export const UpdateFound: Story = {};
export const NoUpdate: Story = { args: { inspect: answer(digest("a")) } };
export const UpdateReading: Story = {
  args: { inspect: () => new Promise(() => {}) },
};
export const UpdateFailed: Story = {
  args: {
    inspect: async () => {
      throw new Error("https://example.com/skills.tar.gz answered 404");
    },
  },
};
