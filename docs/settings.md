# Settings and shared sources

Settings belong to an **installation**, not to the machine you happen to be typing
on. Connecting a remote frontend does not change the server's settings.

```sh
cxz edit                    # settings.jsonc in $VISUAL / $EDITOR / Notepad
cxz edit docker-compose     # the project Compose override
cxz edit share CLAUDE.md    # a file in the shared source directory
```

`settings.jsonc` accepts line and block comments and trailing commas. CLI
preference updates preserve your comments. `cxz edit` writes the schema beside the
file and links it with `$schema`, so editors complete and validate as you type.

Only `settings.jsonc` supplies client settings. A new file starts with
commented-out examples. Other files stay untouched.

## What lives there

- **Model defaults** per agent, for sessions made from this machine; see
  [below](#model-defaults).
- **Connections** — named remote installations, and which is `default`. See
  [remote access](remote.md).
- **History limits** — the client scroll window. See
  [history and retention](history.md).
- **What sessions record** — not in `settings.jsonc`: the manager keeps it, and
  [`cxz manager records`](cli.md#what-sessions-record) and the web (Settings → Session
  records) set it for every project at once. See [history and retention](history.md).
- **Docker** — the shared engine's mode. See [containers and Docker](docker.md).
- **Telemetry** — installation-owned usage collection, retention and queue size.
  See [managed telemetry](managed-telemetry.md). Applied on installation/recreation.
- **File mappings** — below.

Two directories sit beside `settings.jsonc` rather than inside it: `share/`
(below) and `devcontainer/`, your
[default devcontainer template](docker.md#your-own-default-template).

## Model defaults

The account you select with `--account` determines the agent. The client keeps
a separate model default for each agent. A new session uses the first of these
that names a model:

1. `session new --model ID`.
2. `claude_model` or `codex_model` in `settings.jsonc`, also set with
   `cxz config set codex-model ID`. They belong to the machine that runs `cxz` and
   apply on whichever connection it creates the session.
3. The installation's default, which the manager keeps in `model-defaults.json` of
   its state. It is set from the web, in
   [Settings → Installation → New sessions](web-settings.md#installation), and the
   web starts from it too.
4. The provider's default.

`cxz config unset codex-model` leaves the choice to the installation. An existing
session is never changed. A `cxz` that runs inside a project's container does not
reach the manager for this, and skips the third.

## The shared source directory

`share/`, beside `settings.jsonc`, is where you keep files you want delivered into
sessions. `cxz edit share PATH` opens one, creating parent directories as needed.
Reference it as `${CXZ_SHARE_DIR}` in a mapping source.

The [skills](skills.md) library used to live here, under
`${CXZ_SHARE_DIR}/skills/`. It is now the manager's own, written through the
API; skills registered from here are copied in once when the manager starts.

## File mappings

A mapping copies a host file or directory into each session:

| Destination variable | |
|---|---|
| `${AGENT_CONFIG_DIR}` | The session's agent configuration directory |
| `${SESSION_HOME}` | The session's HOME |
| `${WORKSPACE}` | The workspace inside the container |

```jsonc
// in settings.jsonc
"files": [
  { "src": "${CXZ_SHARE_DIR}/CLAUDE.md", "dst": "${AGENT_CONFIG_DIR}/CLAUDE.md" },
]
```

Codex reads its configuration directory itself. Claude is started without any of
its settings sources, so of what is mapped into `${AGENT_CONFIG_DIR}` cxz hands it
these, again on every start:

- `CLAUDE.md`, added to the system prompt. `@path` imports in it are not followed.
- `skills/`, `agents/` and `commands/`, as a plugin named `cxz`, without the
  [front matter that does more than describe](skills.md#what-claude-is-given-of-one).

Anything else there, `settings.json` included, is copied and has no effect on Claude.
Claude is given [what the repository has](skills.md#what-the-repository-has) after
these, and of two with one name the mapped one.

A directory source is copied recursively, preserving the executable bit. A mapping
may be limited to one agent.

Mappings are pushed to projects when a session is resumed or created, and written
at the **next agent start** — saving a mapping never restarts a running agent.
Files the mappings do not name are left alone rather than deleted.

Budget: 512 files and 2 MiB per project, counted across all mappings.

## Repository instructions

`cxz skill repository off` stops cxz from giving Claude the `CLAUDE.md`, skills,
commands and agents of projects' repositories, and `--project` decides for one
project. The default is on. It is kept by the Manager, not in `settings.jsonc`, and
applies at the next agent start. See
[skills](skills.md#what-the-repository-has).

## Preferences the manager pushes

Three things are resolved by the manager and delivered to projects together: file
mappings, the [history policy](history.md), and [MCP](mcp.md) and
[skill](skills.md) activation. All of them apply at the next agent start.

A project runtime older than the manager will not understand a newer push. It is
skipped rather than failing the operation, and the value arrives when that runtime
updates — otherwise a version gap would make the project unusable.
