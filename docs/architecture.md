# Architecture

## Ownership

Everything cxz creates carries a label identifying the installation that owns it.
cxz acts only on what it owns.

A devcontainer VS Code started is **detected and never adopted**. Operating on a
foreign container requires an explicit command and confirmation, and says plainly
what will be lost.

This is the difference that shapes the rest of the design: cxz is not a client for
containers that already exist, it is the owner of containers it made.

## The chain

```
client → manager's private socket (Docker exec stdio)
       → project network, with a capability
       → project runtime
       → session supervisor
       → agent
```

No host port is published. Each hop narrows what the next one can reach: the
capability is scoped to a project, the runtime is scoped to its own project, and the
supervisor to one session. A project container has no manager socket and no
credential directory mounted — an agent cannot reach your other projects or
accounts.

Project TCP is authenticated, not encrypted. The Docker operator is trusted.

## Independence

The supervisor owns the agent, and it is not a child of the manager or of any
frontend. That is what makes the TUI disposable:

- Closing the TUI does nothing to the conversation.
- Replacing the manager reconnects to project networks; agents keep running.
- Two frontends can watch one session, because pending state is server state.

The manager is replaced only when every running session in the installation is
safely idle, which is why updates wait rather than interrupt. See
[updates](updates.md).

## Durability

Each session has a **journal**: an fsynced, ordered record of inputs, replies, tool
activity, approvals and state changes. It is the session's own SQLite database,
`conversation.db`, and that session's supervisor is the only writer. With the
manifests beside it, that is what recovery is driven from. Records are only ever
added, except where a [storage limit](history.md) removes the oldest. What a restart
needs of removed turns — settings, command receipts, background work — is in a table
of its own, by key. The supervisor keeps an outline of the records in memory and
reads what they hold from the file.

The rows a transcript is read from are in the same file. They are derived from the
recorded events and are rebuilt from them when their format changes. Outside it,
`cxz.db` holds the runtime registry, `conversations.db` the search index and
`resources.db` the resources and audit rows. The index can be rebuilt from the
sessions' events; resource metadata and audit history cannot. Back up the volumes.

Audit retains explicit resource-management changes, including session creation,
manual metadata edits, archiving and restoration. Conversation sends and reads,
live output, runtime reconciliation, automatic titles, update-readiness probes,
notification delivery and read cursors do not create audit rows. These operational
facts remain in their journals or state stores. Audit filtering is independent of
the resource Watch recorder, so clients still receive state changes. Existing
audit rows are retained; conversation-history retention does not trim this table.

A page of a conversation is read straight from the session's database, through an
index over its events, so loading a long history never replays the whole of it and
works while the project is stopped. An event and the rows derived from it are
visible to a reader only once committed.

## Resource API

The server is built on payday's generated resource framework. Definitions live in
`proto/cxz`, lifecycle extensions in `proto/ext/cxz`, and `go tool pd gen .`
generates `resource/`, `internal/ent/`, `server/bare/` and `server/pd/`. The
handwritten layer is `server/lifecycle/`: generated sink → publish interceptor →
lifecycle → audit and gate.

| | |
|---|---|
| `ProjectService` | `Add/Get/List/Watch` for registration; `Up/Down/Recreate` for containers; `Paths` streams container directory entries for path completion, as the project's remote user. `Up` does not create a session. |
| `SessionService` | `Add/Get/List/Watch` for conversations; `Resume/Send/Reply/Interrupt/Stop` for runs. |

Resource `Watch` subscribes to explicit resource references. The conversation
journal is separate and durable, read through `Events`/`History` with sequence
cursors — do not confuse the two.

Both resources are payday `global` entities: there is no fabricated tenant or user.
Project `Patch` accepts only name, alias and description, with optimistic version
checks. General `Patch`/`Apply`/`Erase` is closed, and runtime status is not
caller-writable. The API carries no version suffix and no compatibility aliases.

`api/` and `internal/runtimeproto/` define internal runtime view models in a
separate `cxz.runtime` namespace, which is not registered publicly. Runtime session
and vendor IDs are distinct from payday resource IDs.

## Keeping the UI cheap

The TUI subscribes rather than polls. The one-second animation timer never issues a
list RPC.

- Project and session IDs are subscribed through payday `Watch`, in filter batches.
- Change notifications coalesce over 150 ms into a single refresh; notifications
  arriving during one collapse into a single follow-up.
- Changing the subscription set cancels the previous stream, and messages from a
  stale generation are ignored.
- Failures back off from one to thirty seconds and resubscribe with a snapshot.
- A 30-second safety refresh catches what `Watch` cannot see: resources created by
  another client, and account or binding changes.
- The session list returns its related project, account and binding together, so
  there is no per-session `Get`.

On the server side, a Linux project runtime watches journals with inotify and
refreshes only the affected session, coalescing file events over 100 ms. Token
output that only moves `LastSeq` does not produce a list-change notification. A
two-second local liveness check on known PIDs catches deaths that wrote no final
journal record — it is not a Docker or API call. Other platforms rely on the
30-second reconcile.

The manager sees none of those journals. It keeps one `SessionService/Watch` stream
open to each running project runtime, Docker or Kubernetes, and records the states
and pending approvals the runtime sends, so `List`, `Get` and `Watch` on the manager
follow within a second. A stream starts with all of the runtime's sessions, which is
how a restart of either side is caught up with. A runtime that went away, or whose
project was just started or changed, is looked for up to once a second for a minute;
any other every 30 seconds, and a project without a container never. The 30-second
reconcile stays as a safety net.

The manager keeps the project event stream open and caches events before forwarding
them, so a page of 128 contiguous cached events is served from SQLite without
touching the runtime.

## Failure modes worth designing around

- **Container loss** ends its processes and its writable layer. `project up` or
  `session resume` starts a new run and resumes the conversation. Stale approvals
  from the old run fail; old prompts are never replayed.
- **A crash mid-tool-call** can leave `delivery_unknown`. There is no exactly-once
  guarantee; inspect the history before repeating a task.
- **Abrupt loss** can leave manager history incomplete until `project up` recovers
  it. `down`, `project remove` and `project stop` collect final history first,
  which is why they are preferable to killing containers.
- **A version gap** between manager and project runtime is expected during updates.
  Preference pushes a runtime does not understand are skipped rather than failing —
  otherwise the project would be unusable until it updated, and it only updates when
  its sessions are idle.

## Managed telemetry

The installation owns one Collector and ClickHouse pair, independently of its
Manager and agent processes. A project runtime translates loopback OTLP/HTTP to
authenticated OTLP/gRPC over the shared tools directory’s dedicated Unix socket;
Supervisors and auxiliary tasks emit the same normalized usage contract. Projects
receive write-only capabilities rather than database access. Statistics are kept
separately from conversation history with bounded queues and retention. See
[managed telemetry](managed-telemetry.md) for the contract and operational limits.
