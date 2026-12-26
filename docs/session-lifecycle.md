# Session creation and execution

`SessionService.Add` stores a session resource. It validates the project, account,
authentication binding and requested settings, assigns an alias, and returns the
session in `created` state. It does not connect to the project runtime, install
an agent, check provider login, or launch a supervisor. The project can be
stopped or have no container when the resource is added.

`SessionService.Start` starts that stored session. On its first start it prepares
the agent and authentication in an already running project, writes the runtime
manifest and launches the supervisor. It returns after the runtime leaves its
initial starting state. Starting a stopped session uses the existing runtime
manifest. `Resume` remains available and delegates to the same implementation.
Neither RPC starts the project container; use `ProjectService.Start` for that.
A caller that leaves, or whose deadline passes, ends its wait and not the start;
the session's state then says how it ended. See
[projects](projects.md) for the limits.

The creation `client_id` identifies the durable session and makes Add retries
converge on that record. A different creation request reusing the key is rejected.
The manager and project runtime reserve the same runtime identity from that key,
so a failed first start can be retried without creating another session. Existing
sessions keep their original identities.

An unstarted session can be listed, renamed or erased without a runtime. A failed
Start leaves the resource available for retry. A login challenge is returned by
Start; after login, retry Start on the existing session. Canceling login leaves
the resource in place. Before the first run, history is empty and live streams
wait with heartbeats until the runtime is available.

The web creation form calls AuthBinding.Add and Session.Add, then closes and
opens the stored session's conversation. The conversation calls Session.Start
once on entry and presents any session login challenge there. Login completion
retries Start on that session.
The CLI/TUI creation adapters also compose Add and Start explicitly. Storybook
provides separate creation and start delays, and the WASM sandbox implements the
same split without running an agent.

## Forking

A fork takes a snapshot of a settled conversation and then copies it. The
snapshot is short and is taken under the source session's lock: the last event
sequence, the events up to it, and the length of each provider transcript. The
copy is as long as the conversation and holds no lock. The child contains the
events through that sequence and nothing recorded or written to a transcript
afterwards, even when the source's agent goes on producing output.

While the files are being copied:

- Status, history and live streams of the source answer normally, and commands
  to other sessions of the project are not affected.
- Sends (including `/model` and `/effort`), approval answers and permission
  changes to the source wait for the fork to end and then run. A caller that
  gives up while waiting has sent nothing. Resuming the source and another fork
  of it wait as well, as does any request reusing the fork's `client_id`.
- Stopping the source, or terminating its supervisor, cancels the fork and
  removes what it had copied. An agent that exits on its own does not: the
  supervisor stays until the fork is finished. A fork whose caller disconnects
  is canceled.
- An agent or supervisor update treats the source as not ready.

The copy has three minutes (`sessionfork.Deadline`). A fork that fails, is
canceled or runs out of time leaves no child; one cut off by a crash is cleared
by the next request with the same `client_id`. Repeating a request whose fork
finished returns the existing child.

On Linux filesystems that support it (btrfs, XFS), provider files are cloned
with `FICLONE` instead of copied. Elsewhere they are copied.

Each fork ends with one line in the source's `supervisor.log` naming both
sessions and how long the `snapshot`, `copy`, `fsync` and `store` phases took;
`store` includes flushing the child's conversation. The project runtime logs
its own line with the whole supervisor call and `register`, or with every phase
when the source had no supervisor. A supervisor started before this behaviour
keeps its old 45-second limit and lock until the session is restarted.

## When a project runtime is slow

The Manager refreshes every project's session states at once, giving each
project runtime five seconds to answer. A runtime that could not be asked --
it missed the deadline or refused the connection, or Docker or Kubernetes did
not say where it is -- keeps its sessions' last known states and logs
`could not list the runtime's sessions`. A loaded host is the usual cause, and
is not a reason to report its sessions as stopped, which would hide them from
views that leave out stopped sessions. A runtime still silent five minutes
later, or one whose container is missing or not running or whose pod is gone,
has its running sessions reported as `interrupted`.

Inside a project the same holds for one session's supervisor. A supervisor that
is not listening means the session is `interrupted`; one that is slow to answer
leaves the session's last recorded state. It is given half the time there is, so
that what was recorded can still be saved, and other sessions do not wait for it.
A state that could not be refreshed is logged as `session projection` with the
session ID and what it waited for, and retried.
