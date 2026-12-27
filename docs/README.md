# cxz documentation

Start at the [README](../README.md) for what cxz is, how to install it and a quick
start. This is the map of everything else.

## Setting up

| | |
|---|---|
| [installation.md](installation.md) | What gets installed, the workspace root, client state, devcontainer configuration, trust |
| [accounts.md](accounts.md) | Authentication profiles, the two login shapes, session isolation |
| [settings.md](settings.md) | `cxz edit`, `settings.jsonc`, shared sources, file mappings |
| [docker.md](docker.md) | What cxz creates, the shared engine, Compose overrides, remote engines |
| [remote.md](remote.md) | SSH and TCP frontends, named connections, Windows |
| [kubernetes.md](kubernetes.md) | The manager in a cluster, projects as pods with their own volumes |
| [attachment-data-path.md](attachment-data-path.md) | Raw attachment streaming, compatibility, cancellation and processing measurements |
| [web.md](web.md) | Browser client: loopback desktop setup, VPN HTTPS, current support |
| [roster.md](roster.md) | Set up a multi-user hub, register the browser and CLI clients, and grant access to one tenant |
| [web-editor.md](web-editor.md) | Wide-view file preview, devcontainer IDE connection, WASM fake connection and Linux review |
| [web-terminal.md](web-terminal.md) | Conversation shell shortcut, PTY lifetime, authenticated browser transport and WASM simulation |

## Using it

| | |
|---|---|
| [projects.md](projects.md) | Lifecycle, what survives what, names and aliases, purge |
| [tui.md](tui.md) | Keys, slash commands, reading a conversation, scrolling, attachments |
| [approvals.md](approvals.md) | The approval box, question dialogs, permission modes |
| [skills.md](skills.md) | The Agent Skills library and per-project scope |
| [mcp.md](mcp.md) | MCP registrations, global defaults, project activation |
| [memory.md](memory.md) | Retained agent data and shared project memory |
| [auxiliary-ai.md](auxiliary-ai.md) | Background summaries and next-message suggestions |
| [cli.md](cli.md) | Every command |
| [feature-spec.md](feature-spec.md) | Stable feature IDs and client-independent behavioral contracts |
| [client-support.md](client-support.md) | Current CLI, TUI and web support, partial implementations and gaps |
| [web-design.md](web-design.md) | Web design direction: visual simplicity, compact spacing, comfortable controls, stable alignment and meaningful motion |
| [web-settings.md](web-settings.md) | Browser settings file, editor inheritance, language and theme |
| [client-errors.md](client-errors.md) | Browser API error center, recovery signals and bounded history |
| [web-conversation-scroll.md](web-conversation-scroll.md) | Accepted conversation scroll experience and regression reference |
| [storybook.md](storybook.md) | Shared web component previews |

## Running it

| | |
|---|---|
| [updates.md](updates.md) | Channels, what waits for what, pinning, recovering a failed switch |
| [managed-telemetry.md](managed-telemetry.md) | Local Collector/ClickHouse, native and fallback usage, retention and outages |
| [history.md](history.md) | Journals, the two retention budgets, compaction, backups |
| [security.md](security.md) | What cxz protects you from and what it does not |

## Internals

| | |
|---|---|
| [architecture.md](architecture.md) | Ownership, the chain, durability, the resource API |
| [task-synchronization.md](task-synchronization.md) | Task List baselines, changes-only Watch readiness, caching and reconnects |
| [glossary.md](glossary.md) | Names for the parts, and names to avoid |
| [development.md](development.md) | Building, tests, images, diagnostic recordings |

## Records

[plans/where-we-are.md](plans/where-we-are.md) is where a new session starts: what
is finished, what comes next, and the places that have cost days. Read it before
the plan it points at.

The [mobile web plan](plans/mobile-web.md) records the VPN/HTTPS direction,
proposed delivery scope, open decisions and acceptance scenarios. It references
feature IDs; current support is tracked separately in the matrix above.

The [hub plan](plans/hub.md) turns a web gateway into one that several people
sign in to, each with their own nodes, in three phases.

The [Project lifecycle API plan](plans/project-lifecycle-api.md) records the
separation of the resource and container lifecycles, unfiltered registration
visibility, and what replaced Up/Down/Recreate and project Purge: `Start`,
`Stop`, `Remove` and `Erase`. It is implemented; what is left is two decisions,
named at the top of it.

The [service boundaries proposal](plans/service-boundaries.md) is about where
those RPCs live rather than what they do. 26 of `ProjectService`'s 47
hand-written RPCs did not name a Project; it records which service each went to.
Implemented: `ProjectService` is down to 12 hand-written RPCs, and
`InstallationService`, `McpServerService` and `McpConnectionService` carry
the rest. Skills have since become entities (`Skill`, `SkillActivation`).

The [task relations plan](plans/task-relations.md) is about the thing a task
cannot say today: that it is blocked by another task. It measures what is
missing, benchmarks eight task trackers on relation kinds, cycle handling and
status effects, and settles on a `TaskLink` join entity with cycles refused and
blockedness derived rather than stored. Implemented except for the web surface;
the six decisions are listed at the top of it, the three the implementation
reversed at the bottom.

## Generated code

The resource API -- `resource/`, `server/bare/`, `server/pd/`, `internal/ent/`
and the `*_svc.g.proto` service definitions -- is generated by payday from
`proto/` and the `orm`/`payday` annotations in it:

```sh
go run github.com/lesomnus/payday/cmd/pd gen          # write what the schema says
go run github.com/lesomnus/payday/cmd/pd gen --check  # fail if anything is out of step
```

It needs no network and no `buf` installation: every plugin is a tool
dependency in `go.mod`. The runtime API is separate and smaller --
`internal/runtimeproto/cxz.proto` to `api/` -- and `go run ./tools/genproto`
writes it.

`plans/` and `releases/` hold planning notes and release notes, some in Korean.
They record what was intended at a point in time; the pages above are the
reference, and the code wins over both.

There is no hand-written changelog. Git history is the record of what changed.
