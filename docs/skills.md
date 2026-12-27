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
cxz skill add code-review.zip      # or a zip or tar.gz of one
cxz skill add https://example.com/skills.tar.gz   # or see what a URL has, then store it
cxz skill get --to ./x code-review # download it
cxz skill get --zip code-review.zip code-review   # the same as a zip
cxz skill list                     # the installation's defaults
cxz skill remove code-review       # delete it and every decision about it
```

In a browser the same library is under [Settings → Skills](web.md#managing-skills),
which also edits a skill's files in place.

A skill is stored whole: `add` replaces what was under the name, and a file
the new version does not have is gone. The name is the directory's, or for an
archive the one in its frontmatter, and the two have to match: lowercase letters, digits and single
hyphens. `.system` is refused because Codex installs its own skills under that
name. How much a skill may hold is under [Limits](#limits).

Every entry reports a `digest` (`sha256:…`) of its contents, so a client can
tell whether it holds the same skill as an installation without reading it.

### From an archive

A zip, or a gzipped tar, may hold a skill at its root, in a directory, or several
skills, as a repository of them does. With several, say which:

```sh
cxz skill add --path skills/review ./skills.tar.gz
```

A file is executable in the library if it is in the archive. A zip made where there
are no file modes, as on Windows, has none to tell; there a file that begins with
`#!` is. Every file ends up as 0600, or 0700 if it is executable, and nothing else,
in the library and in a session, whose user owns its copy. In a packed archive they are 0644 and 0755.

`skill get --zip`, and **Download** in a browser, pack the skill again. The same
contents always give the same bytes, but not the bytes of an archive made by
something else.

**From a URL**, the Manager fetches the archive, not the machine you type on. The
first `add` stores nothing. It shows the archive's digest and files, and what it
would replace:

```sh
cxz skill add https://example.com/skills/review.zip
cxz skill add --digest sha256:… https://example.com/skills/review.zip
```

The second stores it, if the URL still has what was shown. The library keeps its
own copy and never fetches again by itself.

**To update** one, run the same two commands again. If the URL still has what the
library has, the first says so. A name such as `main.tar.gz` can have something new
at any time, and it does not reach a session until somebody gave its digest.

`cxz skill list` shows the URL and the archive's digest. What follows `?` in the URL
is not kept, since it may be a credential. Editing the skill ends the connection:
it is no longer what the archive had.

What is refused, whole:

| | |
|---|---|
| Names | Absolute ones, `..`, `\`, control characters, anything not UTF-8, one name twice, and names in a skill that differ only in case |
| Kinds, within the skill | Symbolic and hard links, devices, pipes, setuid, setgid and sticky files, encrypted entries |
| Size | What is over a [limit](#limits), of the archive or of the skill in it |
| URLs | Anything but `https`, a user name or password in it, more than 5 redirects, any address that is [not public](security.md#skills-from-an-archive), more than 90 seconds |

Links and the like elsewhere in the archive, outside the skill, are passed over:
nothing there is stored. So is what desktops and Git leave in directories.

A private repository cannot be fetched, because no credential is ever sent.
Download the archive yourself and add the file. A Manager that only reaches the
internet through an HTTP proxy cannot fetch either.

### Limits

| | At most | Why |
|---|---|---|
| A skill | 2,000 files and 16 MiB, `SKILL.md` 256 KiB | It is in memory while it is stored, sent or downloaded, and a download is one message of at most 20 MiB |
| The library, and a person's skills at a hub | 256 skills | They are read as one list |
| All skills that are on for a project, for any of its sessions | 20,000 files and 256 MiB | Each session has a copy of its own, a Claude session two |
| All skills of a person at a hub | 20,000 files and 256 MiB | It is what a project takes, and everybody there shares the hub's disk |
| An archive you send | 32 MiB | It waits on the Manager's or the hub's disk |
| An archive that is fetched | 64 MiB, in 90 seconds | The same |
| What an archive expands to | 256 MiB, 20,000 entries, and a hundred times its size once that is more than 2 MiB | It is read through before anything of it is taken |

An error says which of these it is, how much there was, and what to do. Turning a
skill on is refused when a project would then have too much, and so is replacing one
that is on; nothing is changed then. A skill that is off takes no room in a project.

They are constants, in `internal/skillconfig/limits.go`, and not settings: the hub,
the Manager and the project's runtime each check them, and one with a lower limit
would refuse what the one before it took.

**With an older cxz on one side** everything works that worked before:

- A Manager or a node from before these limits takes skills of up to 512 files and
  2 MiB, and archives of up to 5 MiB. For a larger one the CLI, the browser and the hub
  say to update it. A hub goes on with the other skills.
- A project's runtime from before them takes 512 files and 2 MiB of all skills
  together. Skills there is no room for are left out, which the Manager's log says,
  until the runtime is updated.
- An older CLI cannot send or download more than it knew of.

### What Claude is given of one

The library keeps a skill as it was stored, but Claude is not given all of its
frontmatter. A key such as `allowed-tools` has Claude use a tool without asking,
and a skill may have come from a hub without anyone at this installation reading
it. So when a session starts, `SKILL.md` is written again with only these keys:
`name`, `description`, `when_to_use`, `argument-hint`, `arguments`,
`disable-model-invocation`, `user-invocable`, `model`, `effort`, `context`,
`agent`, `paths`, `license` and `version`. All others are dropped, including the
ones cxz does not know. The rest of the skill is given as it is.

`cxz skill list` and [Settings → Skills](web.md#managing-skills) name the keys
that were dropped:

```
review                   on (inherited)   hub         Review a diff.
                         left out for Claude: allowed-tools, hooks
```

The same goes for the skills, commands and agents you [map](settings.md#file-mappings) into
Claude's configuration directory, which no list shows. A command also loses
`name`; an agent keeps `name`, `description`, `tools`, `disallowedTools`, `model`,
`effort`, `maxTurns`, `color` and `skills`. To have a tool used without being
asked, answer Claude's question or choose the session's permission mode.

Codex reads the files as they were stored.

Skills registered before the library was the manager's own -- directories
under `${CXZ_SHARE_DIR}/skills/` -- are copied in the first time the manager
starts after the change.

## The API

Both are payday entities, served from the manager's files rather than a table
(`server/lifecycle/skills.go`):

| | |
|---|---|
| `SkillService` | `Add` (files, or a `source` to read them from), `Get`, `List`, `Patch` (`enabled` is the installation's default; `files` or a `source` replace the contents whole), `Erase`, `Watch`, and `Upload` (an archive ahead of the call that names it), `Inspect` (what a `source` has, storing nothing), `Download` (the contents), `Export` (a zip of them) and `Resolve` (what a project or a session sees, and whose decision each answer is: `default`, `project` or `session`) |
| `SkillActivationService` | `Add` (a skill, and a project **or** a session), `Get`, `List`, `Patch` (`enabled`), `Erase` (inherit again), `Watch` |

A `source` is an archive, `embedded` or as a `ref` with a `url`; `source_path` is
the skill's directory in it. With a `url`, `Add` and `Patch` need the `digest` that
`Inspect` answered. A skill answers with the `ref` of the archive it came in, without
its bytes. `contents_digest` is what the contents have to be; the hub sends it, and
a node stores nothing else.

A message has no room for a large archive. `Upload` takes one of more than 5 MiB as a
stream of pieces of at most 1 MiB, the first of which says how long all of it is, and
answers its digest. `Inspect`, `Add` and `Patch` then take a `ref` with that `digest`
and no `url`. It goes to the Manager's disk as it comes, and is gone after an hour
without use, or when the Manager starts. A skill of more than 512 files or 2 MiB is
sent the same way, as a zip of its files, with `packed`: then the skill is those files
exactly, and came in no archive.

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
attached, one that attaches later included. An archive is unpacked at the hub, and
each node checks that it was given the contents the hub has. A hub does not fetch
from a URL. The hub then owns its contents and
its default (`enabled`): switching it with `cxz skill enable` on a node lasts
until the hub compares the two, within a minute. What a project or a session
decided stays the node's.

- A skill edited on the node (`cxz skill add`) is not replaced. The hub shows a
  conflict, and its owner chooses the hub's version or the node's.
- A skill deleted on the node comes back. Remove it at the hub, or disable it for
  the project.
- A skill only the node has is left alone, until its owner has the hub keep it.
- Removing the node from the hub leaves every skill in place, as the node's own.

A node remembers which of its skills a hub brought: `cxz skill list` shows `hub`
for one, until somebody stores other contents there or the node is removed from
the hub. The node learns of its removal when the hub refuses it, so one that was
away shows `hub` until it next reaches the hub. Taking the hub out of a gateway's
configuration without removing the node there does not clear it.

See [using it](web.md#skills-on-every-node) and [the design](plans/hub.md#phase-4-state-the-hub-owns).

## Delivery

Before a session is resumed or created, the manager pushes the project its
skills alongside file mappings and MCP configuration: every skill any of the
project's sessions may see, and a plan saying which session gets which. An
unactivated skill costs the project nothing, not even the bytes. A change is
also pushed to running projects at once.

The project's runtime keeps each skill once, under the digest of its contents. The
Manager offers it the digests, the runtime answers which it does not have, and only
those are sent, one skill at a time and in pieces. So a session start sends nothing
that did not change, however much there is, and neither side ever holds more than one
skill in memory. The runtime checks the limits and the digest of what arrives, and
again the digest of what it has before a session gets it. What no skill has any more
is deleted.

At a start the files that are there are compared with what they should be, by their
bytes and modes, and only those that differ are written. A file or link that an agent
put in their place is replaced.

Each session's skills land in its agent configuration directory at
`skills/<name>/`, with the executable bit preserved so `scripts/` runs. They
apply at the session's **next agent start**; saving never restarts an agent.
Resuming a session keeps its conversation, so turning a skill on for a session
is: decide, then restart that session.

Codex reads that directory itself. Claude is started without any of its settings
sources, because the agent can write its configuration directory and a
`settings.json` there could allow tools without asking; that leaves out the skills
beside it too. So cxz also lays the session's skills out as a Claude plugin named
`cxz`, put right on every start, with nothing else in it, and hands Claude that. Claude lists such a skill
as `cxz:<name>`; `/<name>` works as well.

cxz owns that directory. A name it does not deliver to the session is one it
delivered before and no longer does, so it is removed — turning a skill off
takes it away rather than leaving it behind. Dot-prefixed entries are left
alone, which is where Codex keeps its own `.system` skills.

A project runtime older than the manager does not know the push and is skipped
rather than treated as a failure; the skills arrive when that runtime updates.
One that knows the push but not the plan lays out every skill its project
carries for every session.

## What the repository has

A Claude session is also given what the project's repository keeps for Claude,
read from the workspace on every start:

| In the workspace | Given as |
|---|---|
| `CLAUDE.md`, `.claude/CLAUDE.md`, `CLAUDE.local.md`, and the files they import with `@path`, up to four deep | Text in the system prompt, after cxz's own and the user's `CLAUDE.md` |
| `.claude/skills/<name>/` | A skill, `repo:<name>` |
| `.claude/commands/**/*.md` | A command, `/repo:<name>`, with `:` for each directory |
| `.claude/agents/**/*.md` | An agent |

Nothing else is. `.claude/settings.json`, `.claude/settings.local.json`, hooks,
`.mcp.json` and plugins of the repository have no effect. They could allow a tool
without asking, and the agent can write them. Front matter can do that too, so it
is reduced [as for the user's own](#what-claude-is-given-of-one): `allowed-tools`,
`hooks`, `mcpServers`, `permissionMode`, `memory` and any key cxz does not know are
dropped.

Codex reads `AGENTS.md`, `.agents/skills` and `.codex/skills` in the repository
itself, and neither cxz nor this setting has a part in that.

**Names.** The user's win. A repository's skill, command or agent is left out when
the session has one of that name from the library or a mapped file; skills and
commands share their names. One that is off for the session does not count.

**Links.** Files are opened from the workspace down. A link to elsewhere in the
workspace is followed, and one that leads out of it is not.

**Limits.** What is over one is left out, or cut, and the session starts anyway:

| | |
|---|---|
| An instructions file | 64 KiB, and 128 KiB and 32 files together. A longer one is cut after a whole line, and Claude is told to read the rest |
| Skills, commands, agents | 64 of each, 512 files and 2 MiB together, 256 KiB for each `SKILL.md`, command or agent |
| Descriptions | 1024 bytes, for an agent 4096 |
| Looking | 4096 files and directories of `.claude`, eight directories deep |

**What Claude Code does and this does not:**

- A `CLAUDE.md` in a subdirectory is not loaded when Claude gets there. The system
  prompt tells Claude to read it before working on files there.
- Skills, commands and agents in a subdirectory's `.claude`, and `.claude/rules`,
  are not given.
- Directories above the workspace are not looked at. A project's container does
  not have them.
- A `` !`command` `` in a skill or command is refused, and the skill with it,
  because Claude cannot ask there. That is so for the library's skills as well.
- Files with a name that begins with a dot are left out of skills.
- A change is seen at the next agent start, not at once.

### Switching it off

It is on. `cxz skill repository` shows and sets it, for the installation or for a
project:

```sh
cxz skill repository                        # the default, and projects that differ
cxz skill repository off                    # the default
cxz skill repository --project web on       # this project decides
cxz skill repository --project web inherit  # follow the default again
```

In a browser it is **From the repository** in [Settings → Skills](web.md#managing-skills).

### Where each came from

`cxz skill list --session tea` lists the library's skills with `user` or `hub`,
and after them everything the repository has, with why any of it is not given:

```
review                   on (inherited)   hub         Review a diff.

From the repository, at the next start of Claude:
CLAUDE.md                on               instructions
deploy                   on               skill       Deploy to staging.
review                   shadowed         skill       by the skill in the library
```

It is what the next start would give, read now. The project's runtime reads it, so
the project has to be running. A runtime older than this gives sessions nothing of
the repository, and is said to be one that cannot list it.

## What this is not for

Skills that belong to a repository and can be committed should live in the
repository, where version control covers them and people not using cxz still get
them. Both agents are given them there, as above. This library is for the ones that
cannot be committed: personal workflow, organisation-internal procedure, or a
skill for a repository you do not own.
