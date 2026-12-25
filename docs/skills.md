# Skill management

An [Agent Skill](https://agentskills.io/specification) is a directory holding a
`SKILL.md` with YAML frontmatter (`name`, `description`) and optional
`scripts/`, `references/` and `assets/`. Both supported agents read the format,
so one library serves either of them and nothing has to be declared per provider.

cxz stores the library once per installation and decides who sees each skill:
the installation's default, a project's decision, and a session's. A skill
nobody enabled reaches nobody.

## The library

The manager keeps the library in its own state and it is written and read
through the API, so it works the same on a Docker or a Kubernetes installation
and from any client, on the manager's host or not:

```sh
cxz skill add ./code-review        # store a local directory, replacing any skill of that name
cxz skill get --to ./x code-review # download it
cxz skill list                     # the installation's defaults
cxz skill remove code-review       # delete it and every decision about it
```

In a browser the same library is under [Settings → Skills](web.md#managing-skills),
which also edits a skill's files in place.

A skill is stored whole: `add` replaces what was under the name, and a file
the new version does not have is gone. The name is the directory's, which the
`name` in its frontmatter has to match: lowercase letters, digits and single
hyphens. `.system` is refused because Codex installs its own skills under that
name. A skill holds at most 512 files and 2 MiB, which is also what one delivery
may carry.

Every entry reports a `digest` (`sha256:…`) of its contents, so a client can
tell whether it holds the same skill as an installation without reading it.

Skills registered before the library was the manager's own -- directories
under `${CXZ_SHARE_DIR}/skills/` -- are copied in the first time the manager
starts after the change.

## The API

Both are payday entities, served from the manager's files rather than a table
(`server/lifecycle/skills.go`):

| | |
|---|---|
| `SkillService` | `Add` (name and files), `Get`, `List`, `Patch` (`enabled` is the installation's default; `files` replace the contents whole), `Erase`, `Watch`, and `Download` (the contents) and `Resolve` (what a project or a session sees, and whose decision each answer is: `default`, `project` or `session`) |
| `SkillActivationService` | `Add` (a skill, and a project **or** a session), `Get`, `List`, `Patch` (`enabled`), `Erase` (inherit again), `Watch` |

A skill is named by `id` or `name`. `desc` and `digest` are read from the
contents and cannot be written. A patch carries the `date_updated` it was read
at, or `date_updated_force`. A scope that already decided about a skill changes
its decision with `Patch`; adding a second one is refused.

## Who sees a skill

Three levels, the narrowest winning:

```sh
cxz skill enable code-review                        # the installation's default
cxz skill disable --project web code-review         # this project decides
cxz skill enable --session tea deploy               # this session decides, within its project
cxz skill inherit --session tea deploy              # follow the project again
cxz skill inherit --project web code-review         # follow the default again
cxz skill list --session tea                        # what that session sees, and why
```

The web sets the first two; a session's decision needs the CLI.

`list` reports each skill as `on`/`off` with `(inherited)`, `(project)` or
`(session)`, so whose decision an answer is stays visible.

**New skills start disabled.** A skill's name and description are loaded into
every session's context whether or not the skill is used, so switching one on
everywhere is a decision rather than the default. Changing a default affects
only those still inheriting it.

## Skills kept at a hub

On a [hub of several people](web.md#several-people-on-one-gateway) a person can
keep a skill once, and the hub brings it to the library of each node they
attached, one that attaches later included. The hub then owns its contents and
its default (`enabled`): switching it with `cxz skill enable` on a node lasts
until the hub compares the two, within a minute. What a project or a session
decided stays the node's.

- A skill edited on the node (`cxz skill add`) is not replaced. The hub shows a
  conflict, and its owner chooses the hub's version or the node's.
- A skill deleted on the node comes back. Remove it at the hub, or disable it for
  the project.
- A skill only the node has is left alone, until its owner has the hub keep it.
- Removing the node from the hub leaves every skill in place.

A node cannot tell which of its skills a hub brought. Its Settings page says so
only when it is opened through that hub, which can be asked.

See [using it](web.md#skills-on-every-node) and [the design](plans/hub.md#phase-4-state-the-hub-owns).

## Delivery

Before a session is resumed or created, the manager pushes the project its
skills alongside file mappings and MCP configuration: every skill any of the
project's sessions may see, and a plan saying which session gets which. An
unactivated skill costs the project nothing, not even the bytes. A change is
also pushed to running projects at once.

Each session's skills land in its agent configuration directory at
`skills/<name>/`, with the executable bit preserved so `scripts/` runs. They
apply at the session's **next agent start**; saving never restarts an agent.
Resuming a session keeps its conversation, so turning a skill on for a session
is: decide, then restart that session.

Codex reads that directory itself. Claude is started without any of its settings
sources, because the agent can write its configuration directory and a
`settings.json` there could allow tools without asking; that leaves out the skills
beside it too. So cxz also lays the session's skills out as a Claude plugin named
`cxz`, made again on every start, and hands Claude that. Claude lists such a skill
as `cxz:<name>`; `/<name>` works as well.

cxz owns that directory. A name it does not deliver to the session is one it
delivered before and no longer does, so it is removed — turning a skill off
takes it away rather than leaving it behind. Dot-prefixed entries are left
alone, which is where Codex keeps its own `.system` skills.

A project runtime older than the manager does not know the push and is skipped
rather than treated as a failure; the skills arrive when that runtime updates.
One that knows the push but not the plan lays out every skill its project
carries for every session.

## What this is not for

Skills that belong to a repository and can be committed should live in the
repository, where version control covers them and people not using cxz still get
them. Codex reads them there. A Claude session in cxz does not: it loads neither
the repository's `.claude/` nor its `CLAUDE.md`, for the reason above. This library is for the ones that
cannot be committed: personal workflow, organisation-internal procedure, or a
skill for a repository you do not own.
