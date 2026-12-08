# Skill management

An [Agent Skill](https://agentskills.io/specification) is a directory holding a
`SKILL.md` with YAML frontmatter (`name`, `description`) and optional
`scripts/`, `references/` and `assets/`. Both supported agents read skills from
their own configuration directory, which cxz gives each session, so one library
serves either of them and nothing has to be declared per provider.

cxz stores the library once per installation and decides who sees each skill:
the installation's default, a project's decision, and a session's. A skill
nobody enabled reaches nobody.

## The library

The manager keeps the library in its own state and it is written and read
through the API, so it works the same on a Docker or a Kubernetes installation
and from any client, on the manager's host or not:

```sh
cxz skill add ./code-review        # store a local directory, replacing any skill of that name
cxz skill add ./skills.zip --path skills/review          # or one skill out of a zip or tar.gz
cxz skill add https://example.com/r.tar.gz --digest sha256:… --path skills/review
cxz skill get code-review --to ./x # download it
cxz skill list                     # the installation's defaults
cxz skill remove code-review       # delete it and every decision about it
```

A skill is stored whole: `add` replaces what was under the name, and a file
the new version does not have is gone. The name is the directory's, or for an
archive what its frontmatter declares unless `--name` says; the `name` in the
frontmatter has to match it either way: lowercase letters, digits and single
hyphens. `.system` is refused because Codex installs its own skills under that
name. A skill holds at most 512 files and 2 MiB, which is also what one delivery
may carry.

Every entry reports a `digest` (`sha256:…`) of its contents, so a client can
tell whether it holds the same skill as an installation without reading it.

### Archives

Agent Skills names no package format, so cxz takes the two a skill is usually
found in: a **zip** (what Claude.ai takes and APM's registry publishes) and a
**gzipped tar** (a repository's release). One archive may hold many skills;
`--path` (`source_path`) names the directory of the one to add, and is empty
when the archive's root is the skill. An archive whose root is a single
directory and nothing else -- a skill zipped as its folder, a tarball's
`<repo>-<sha>/` -- is read from inside it. Inside the skill only regular files
are taken: a link there is refused. An archive is at most 32 MiB.

A URL has to be `https` and come with the `sha256:` digest of what it answers.
The manager fetches it (payday's `asset` package) only from a public address --
not loopback, a private network or link-local, where a cluster's or a cloud's
own services answer -- and refuses anything that is not what the digest says. A
skill's own source (`skill-archives/NAME.zip`) handed back is read from the
manager itself, not fetched.

What the manager keeps is the skill's directory, not the archive. It hands the
skill back packed again -- the same zip for the same skill, whatever it arrived
in -- at `skill-archives/NAME.zip` beside its RPCs, and through `Download` for a
client that reaches it by RPC alone.

Skills registered before the library was the manager's own -- directories
under `${CXZ_SHARE_DIR}/skills/` -- are copied in the first time the manager
starts after the change.

## The API

Both are payday entities, served from the manager's files rather than a table
(`server/lifecycle/skills.go`):

| | |
|---|---|
| `SkillService` | `Add` (`source`, `source_path`, and optionally `name`), `Get`, `List`, `Patch` (`enabled` is the installation's default; a `source` replaces the contents whole), `Erase`, `Watch`, and `Download` (the archive's bytes) and `Resolve` (what a project or a session sees, and whose decision each answer is: `default`, `project` or `session`) |
| `SkillActivationService` | `Add` (a skill, and a project **or** a session), `Get`, `List`, `Patch` (`enabled`), `Erase` (inherit again), `Watch` |

A skill is named by `id` or `name`. `desc` and `digest` are read from the
contents and cannot be written.

`source` is a [`payday.Asset`](https://github.com/lesomnus/payday/blob/main/proto/payday/asset.proto):
a request gives the archive's bytes (`embedded`) or a `ref` to fetch, and every
answer carries a `ref` to the manager's own copy -- `skill-archives/NAME.zip`,
relative to the connection, with its digest and size. That is not the URL a
skill was added from: the manager does not keep where it came from, only what
it is. A patch carries the `date_updated` it was read
at, or `date_updated_force`. A scope that already decided about a skill changes
its decision with `Patch`; adding a second one is refused.

## Who sees a skill

Three levels, the narrowest winning:

```sh
cxz skill enable code-review                        # the installation's default
cxz skill disable code-review --project web         # this project decides
cxz skill enable deploy --session tea               # this session decides, within its project
cxz skill inherit deploy --session tea              # follow the project again
cxz skill inherit code-review --project web         # follow the default again
cxz skill list --session tea                        # what that session sees, and why
```

`list` reports each skill as `on`/`off` with `(inherited)`, `(project)` or
`(session)`, so whose decision an answer is stays visible.

**New skills start disabled.** A skill's name and description are loaded into
every session's context whether or not the skill is used, so switching one on
everywhere is a decision rather than the default. Changing a default affects
only those still inheriting it.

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
repository, where both agents already read them, version control covers them,
and people not using cxz still get them. This library is for the ones that
cannot be committed: personal workflow, organisation-internal procedure, or a
skill for a repository you do not own.
