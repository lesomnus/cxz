# cxz

Run **Claude Code and Codex in devcontainers cxz owns**, with durable history and
conversations you can walk away from.

The agent runs on the server, not in your terminal. Close the terminal, lose the
network, replace the manager — the conversation continues and is waiting where you
left it. Every session gets its own agent configuration, HOME, cache and login, so
a personal and a company subscription can work in the same repository without
seeing each other.

Go + [xli](https://github.com/lesomnus/xli) CLI + payday gRPC + SQLite + Bubble
Tea. Linux hosts the containers; a Windows or Linux client can drive it remotely.

Successor to [cld](https://github.com/lesomnus/cld).

## Requirements

- **Host:** Linux with Docker or a [Kubernetes cluster](docs/kubernetes.md#install).
  Node and the agent binaries are managed inside containers.
- **Client (optional):** Windows or Linux, connecting over SSH or authenticated
  TCP. Needs neither Docker nor Go.

## Install

For Kubernetes, [install with Kustomize](docs/kubernetes.md#install) and
run a standalone manager or connect a worker to an existing hub.
For a Docker host, run the following commands.

```sh
CGO_ENABLED=0 go build -o cxz ./cmd/cxz
./cxz install --workspace-root /absolute/path/holding/your/projects
```

Prebuilt binaries and checksums are on the
[releases page](https://github.com/lesomnus/cxz/releases).

`install` builds a manager image, starts it in the background, waits for its API
and returns. Projects must live under the workspace root you give it.

## Quick start

```sh
cxz account add codex personal    # register an authentication profile
cxz account login personal        # Codex logs in once, centrally
cxz up .                          # prepare this project's container
cxz session new --account personal .   # start a conversation
cxz                               # list the sessions
cxz chat SESSION                  # open one
```

`SESSION` is the alias in the list. Then type; `Ctrl+S` sends.

`Ctrl+D` leaves and the agent keeps working. Run `cxz chat` again whenever.

What each step does:

1. **An account is an authentication profile**, not a cxz user. It logs in
   once, and its token is supplied to projects: for Claude, the one that
   `claude setup-token` makes. A Claude account can log in per session instead.
2. **`cxz up` prepares, it does not start an agent.** It uses the directory's
   `devcontainer.json`, or a plain Debian devcontainer if there is none.
3. **`cxz chat` is the TUI**, the conversation of one session. For several at once,
   use several terminals or tmux. `cxz` with no subcommand lists the sessions, and
   the other subcommands print and exit.

## Concepts

| | |
|---|---|
| **Installation** | One manager, its containers, volumes and ownership identity. |
| **Project** | A registered workspace directory plus the container cxz owns for it. |
| **Session** | One conversation: its own agent, account, configuration and history. |
| **Run** | One agent process serving a session. Resuming starts a new run; the conversation carries on. |
| **Account** | An agent authentication profile. A stopped session can [change to another](docs/accounts.md#changing-a-sessions-account) of the same agent. |

Full list in the [glossary](docs/glossary.md).

For web UI decisions, see the [design principles](docs/web-design.md). For local
component previews, see the [Storybook guide](docs/storybook.md).

## Commands you will actually use

```sh
cxz                                   # list the sessions
cxz chat lamp                         # open one, by its alias
cxz up .                              # prepare a project
cxz down .                            # remove its containers, keep everything else
cxz project exec web -- go test ./...  # run something in the container
cxz project shell web
cxz session new --account personal .   # start a conversation from a script
cxz project ls                        # add --format json for scripts
cxz --endpoint ssh://user@host        # the sessions of another installation
```

Flags come before positional arguments. Every command has `--help`, and help works
without a running manager.

## Keys worth knowing

| | |
|---|---|
| `Ctrl+S` | Send. `Enter` inserts a newline |
| `Tab` | Between pending approvals and the composer |
| `Enter` / `Backspace` | Allow / deny the focused approval |
| `F4` or `Esc` `Esc` | Interrupt the turn |
| `Ctrl+End` | Jump to the latest output |
| `Ctrl+D` | Leave; the agent keeps running |
| `/help` | Shortcut help, without prompting the agent |

Everything else: [the TUI](docs/tui.md).

## Documentation

**Setting up** — [installation](docs/installation.md) ·
[accounts](docs/accounts.md) · [settings](docs/settings.md) ·
[containers and Docker](docs/docker.md) · [remote access](docs/remote.md)

**Using it** — [projects and sessions](docs/projects.md) ·
[the TUI](docs/tui.md) · [approvals and questions](docs/approvals.md) ·
[skills](docs/skills.md) · [MCP](docs/mcp.md) · [memory](docs/memory.md) ·
[auxiliary AI](docs/auxiliary-ai.md) · [CLI reference](docs/cli.md)

**Running it** — [updates and versions](docs/updates.md) ·
[history and retention](docs/history.md) · [security](docs/security.md)

**Internals** — [architecture](docs/architecture.md) · [glossary](docs/glossary.md)
· [development](docs/development.md)

Index: [docs/README.md](docs/README.md).

## Limits worth knowing before you rely on it

- **Sessions of a project share its workspace.** Several can run at once, and nothing
  keeps two agents from editing the same file.
- **Journals hold your source and may hold secrets.** Do not publish them.
- **Back up the state volumes and your workspace.** SQLite alone is not a backup.
- **Crashes can leave a tool call in an unknown state.** There is no exactly-once
  guarantee; check the history before repeating a task.
- Claude runs with its default tool set. cxz does not sandbox the agent beyond the
  devcontainer it owns.
