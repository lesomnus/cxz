# CLI reference

`cxz` with no subcommand opens [the TUI](tui.md). Every subcommand prints its result
and exits — nothing attaches.

`--help` is generated for every command and works without a running manager, as
does completion:

```sh
source <(cxz completion zsh)
```

Root help and completion group commands by purpose. **Resources** contains
`project`, `session`, `account`, `binding`, the locally configured `connection`, and `hub`.
**Workspace** contains workspace lifecycle, web access, and configuration commands.
**Integration** contains `devcontainer`, `github`, `gitconfig`, `docker`, and
shell `completion`.
`version` belongs to **Installation**, while the development diagnostic
`terminal-info` belongs to **Internal runtime**. Categories do not change command
paths (for example, `cxz project ls`).

## Two rules that catch people

**Flags come before positional arguments.**

```sh
cxz session new --account personal .      # correct
cxz session new . --account personal      # rejected
```

**Global options come before the subcommand.**

```sh
cxz --state /private/state project up .
```

`project exec` is the exception in the other direction: everything after `--` is
passed through verbatim.

## Global options

| | |
|---|---|
| `--endpoint NAME_OR_URL` | A connection name, or `ssh://`, `mtls://`, `tcp://`, `hub://`, `local://`, `unix://`. Or `CXZ_ENDPOINT`. [Which commands use it](#which-commands-reach-another-machine). |
| `--token-file FILE` | Bearer token for a `tcp://` endpoint. Or `CXZ_TOKEN_FILE`. |
| `--session ID_OR_ALIAS` | Which session the TUI opens on. |
| `--state DIR` | Client and runtime state directory. Use the same one consistently. |
| `--format table\|json` | JSON preserves every field; table is for reading. |
| `-x`, `--exit-on-error` | Return errors instead of offering interactive recovery. |

## Installation

```sh
cxz install --workspace-root DIR    # start the background manager
cxz install --recreate              # replace it, keeping project processes and data
cxz uninstall                       # remove the manager only
cxz version                         # client build and pinned agent versions
```

## Projects

```sh
cxz up WORKSPACE                    # prepare and print project data; no session
cxz down WORKSPACE                  # remove containers; keep everything else
cxz project add --name NAME --alias ALIAS WORKSPACE
cxz project set --name NAME --alias ALIAS PROJECT
cxz project up PROJECT              # recreate and resume
cxz project recreate --yes PROJECT  # rebuild; writable layer lost
cxz project recreate --yes @all     # rebuild every running owned project
cxz project stop PROJECT            # stop the container, keep it; interrupts a running start
cxz project start PROJECT           # start the container it already has
cxz project remove PROJECT          # remove the container, keep everything else
cxz project erase --yes PROJECT        # delete this project and its owned data
cxz project ls                      # owned and foreign projects
cxz project logs PROJECT            # provisioning output; alias, name, path or ID
cxz project shell PROJECT
cxz project exec PROJECT -- COMMAND...
```

`up` prepares and returns without creating a session or starting an agent.
A configuration that would be refused, or that is not [trusted](security.md#what-the-trust-check-sees),
stops `recreate` before the old container is removed.

`recreate` requires `--yes` because the writable layer is lost and attached editors
disconnect.

`@all` is the one target that is not a project. It recreates every **running**
owned project, one after another, and prepares them without opening sessions —
recreating a dozen projects does not start a dozen agents. Projects that are
stopped are left alone; they read the current configuration when they next come
up. Foreign containers are never touched. Without `--yes` it lists the targets
and changes nothing. A project that fails is named and the rest are still
attempted, and the command then fails, so a partial pass is not reported as a
pass. Per-project flags (`--config`, `--name`, `--alias`, `--agent`) and
session flags (`--account`, `--model`) are refused with `@all`.

`!all` is accepted for the same thing, but needs quoting: interactive bash and
zsh read a leading `!` as a history event. `@all` is the spelling to type, and
matches `cxz use @edge`.

A `PROJECT` argument resolves as exact ID or path, then alias, then an unambiguous
display name.

## Sessions

```sh
cxz session new --account ACCOUNT [--model ID] [--name NAME] [--alias ALIAS] WORKSPACE
cxz session ls
cxz session get ID
cxz session send ID "text"
cxz session cancel ID                # take back a message the agent has not taken
cxz session reply ID REQUEST_ID allow|deny [ANSWERS_JSON]
cxz session interrupt ID
cxz session resume ID
cxz session stop ID
cxz session events ID [AFTER_SEQ]
cxz session export [-o FILE] [--force] ID
cxz session import --project PROJECT [--account ACCOUNT] [--name NAME] [--alias ALIAS] FILE
```

`--account` is required from a script; interactive runs offer a picker. Sessions
accept their alias anywhere an ID is taken.

`send` into a running turn is not refused: cxz holds the message and reports
`queued`, then gives it to the agent at the first moment it can take one. Only
one message waits at a time — a second is refused while the first is still
waiting — and `session cancel` takes it back. `session get` shows what is
waiting. See [sending while the agent works](tui.md#sending-while-the-agent-works).

Event streams reconnect by cursor. Mutations are never retried blindly; these APIs
accept an idempotency key so retrying is your decision.

### Moving a session

`export` writes a settled session to a file and `import` makes a new, stopped
session from it, in the same installation or another. Either side can be a
remote connection, named the way any command names one:

```sh
cxz --endpoint office session export -o lamp.cxz-session lamp
cxz --endpoint home session import --project web lamp.cxz-session

cxz --endpoint office session export -o - lamp \
  | cxz --endpoint home session import --project web -
```

The session and `--project` also accept `CONNECTION::NAME` in place of
`--endpoint`. Without `-o` the file is `./ID.cxz-session`. An
existing file is refused unless `--force` is given, and a file appears only once
it is complete. `-` is standard output for `export` and standard input for
`import`; a terminal is refused for both. Both stream, so the client never holds
a whole conversation.

`import` prints the new session's alias and ID. By default the session continues
under the account it ran on, which is registered at the destination if it is
missing there. `--account` names one of the destination's own accounts instead,
of the same agent; it is needed when both installations use one alias for
different provider accounts. A damaged or incomplete file is refused, by the
client and again by the server, and an import that fails or is interrupted leaves
no session behind.

Importing is safe to repeat. The same file with the same project, `--account`,
`--name` and `--alias` answers with the session the first import made instead of
making a second one, so after a lost connection run the same command again. A
different `--name` or `--alias` makes another session.

**No login is carried.** The session continues under the destination's account,
and whether a provider accepts another account resuming a transcript is
**untested**. Kubernetes projects are **not supported yet**, in either direction.
These two commands are not in the Windows client. See
[moving a session](projects.md#moving-a-session-to-another-installation) for
everything that is and is not carried.

## Conversation search

```sh
cxz conversation search TEXT                 # every project, last 30 days, newest first
cxz conversation search --match regex|fuzzy --ignore-case TEXT
cxz conversation search --project NAME --exclude NAME TEXT
cxz conversation search --since 2026-08-01 --until 2026-09-01 TEXT
cxz conversation search --window 7d --limit 50 --snippet 300 TEXT
cxz conversation search --continue CURSOR
cxz conversation search --tools --progress TEXT
```

One window of time per search, newest first, grouped by conversation; the summary
prints the cursor for the rest of the window and the command for the window
before it. Answers come from the installation's conversation index, which is kept
current as events are recorded — a conversation it has not reached yet is
reported rather than omitted. `--project`/`--exclude` take a name, alias,
workspace path or id, and an unknown one is refused rather than quietly searching
everything. Spans accept `36h`, `14d`, `2w` or `3mo`; times accept RFC3339,
`YYYY-MM-DD` or `90d ago`. See [searching it](history.md#searching-it).

## Accounts

```sh
cxz account add [--name "Display Name"] AGENT ALIAS
cxz account login ALIAS
cxz account login --session SESSION ALIAS     # Claude, per session
cxz account ls
cxz account get ALIAS
cxz account status ALIAS
cxz account retire ALIAS                       # nothing new uses it; its sessions stay
cxz account restore ALIAS                      # back in use
cxz backend ls                                 # available auth strategies
cxz binding ls ALIAS                           # project bindings; metadata only
cxz github sync                                # host gh credentials into projects
cxz gitconfig sync                             # refresh host Git settings in all running projects
```

Registering and logging in are separate. See [accounts](accounts.md).

## Settings

```sh
cxz edit                            # settings.jsonc
cxz edit docker-compose             # the shared Compose override
cxz edit share PATH                 # a file in the shared source directory
cxz devcontainer render [PROJECT]   # write out the devcontainer in effect
cxz devcontainer docker-compose [PROJECT]   # print the merged Compose configuration
cxz config show
cxz config set claude-model ID
cxz config unset codex-model
cxz config files                    # host file mappings
```

`devcontainer render` answers "what is actually applied". It writes the
configuration cxz handed the devcontainer CLI, every Compose file in merge order
and their merged result into a directory, then prints its path. Your
`.devcontainer` is read, never written; see
[the shared Compose override](docker.md#the-shared-compose-override).
A file outside the workspace is named and [not shown](security.md#files-a-project-names).
`devcontainer docker-compose` prints just the merged Compose configuration, for
piping into `yq` or a diff.

## Skills and MCP

```sh
cxz skill list [--project PROJECT | --session SESSION]
cxz skill add PATH                          # store a local directory with SKILL.md
cxz skill get [--to DIR] NAME
cxz skill remove NAME
cxz skill enable [--project PROJECT | --session SESSION] NAME
cxz skill disable [--project PROJECT | --session SESSION] NAME
cxz skill inherit (--project PROJECT | --session SESSION) NAME

cxz mcp list [--project PROJECT]
cxz mcp add ID FILE
cxz mcp remove ID
cxz mcp enable [--project PROJECT] ID
cxz mcp disable [--project PROJECT] ID
cxz mcp inherit --project PROJECT ID
cxz mcp logs --project PROJECT --session SESSION ID
cxz mcp restart --project PROJECT --session SESSION ID
```

Both follow the same shape: a global default, with an optional per-project override,
and `inherit` to drop the override. Skills add a third, narrowest level, a
session's own decision (`--session`). See [skills](skills.md) and [MCP](mcp.md).

## Auxiliary AI

```sh
cxz ai list
cxz ai models ACCOUNT
cxz ai login ACCOUNT                 # dedicated login, on the manager host
cxz ai set --account ACCOUNT --model MODEL [--effort EFFORT] summary
cxz ai set --account ACCOUNT --model MODEL [--effort EFFORT] suggestion
cxz ai set --account ACCOUNT --model MODEL [--effort EFFORT] title
cxz ai disable summary|suggestion|title
cxz ai status SESSION
cxz ai cancel SESSION
cxz ai title SESSION                 # generate from retained completed turns
cxz ai title --text TITLE SESSION    # name it without a model
```

Background summaries, next-message suggestions and session titles, on their own
account. `set` and `disable` name a kind, `models` and `login` name an account,
and the rest name a session. Generating a title needs a configured title profile
and an idle session; naming one with `--text` needs neither, and either way
automatic naming for that session ends. See
[auxiliary AI](auxiliary-ai.md).

## The shared Docker engine

```sh
cxz docker status
cxz docker up                       # apply configuration; restarts Docker workloads
cxz docker down                     # remove the engine, keep its images and volumes
cxz docker sync                     # save configuration without restarting
```

## Updates

```sh
cxz use                             # running version, channel, pin state (JSON)
cxz use @edge | @stable | vX.Y.Z
cxz use --unpin
cxz self-update [--ref REF] [--client-only]
cxz self-update status|check|enable|disable [--server]
cxz self-update retry --server --project PROJECT
cxz manager update IMAGE            # explicit tag or digest, never latest
cxz manager rollback                # the recorded previous image
```

`--server` manages the manager's policy and only works on the Linux host. See
[updates](updates.md).

## Diagnostics

```sh
cxz manager doctor                  # read-only health checks
cxz manager logs
cxz project logs PROJECT
cxz terminal-info                   # terminal environment and palette; no manager needed
```

## Remote access

```sh
cxz --endpoint ssh://user@host
cxz --endpoint mtls://host:7349             # needs cxz connection enroll
cxz --endpoint tcp://host:7349 --token-file FILE
cxz --endpoint hub://cxz.example/box        # needs cxz hub login
cxz --no-enroll                             # never enroll or renew over SSH this run
```

### Which commands reach another machine

`--endpoint` (or `CXZ_ENDPOINT`), or a connection's name before a project or
session, as in `work::SESSION`, sends these there:

- the TUI, `cxz` without a subcommand
- `session ls`, `get`, `send`, `cancel`, `reply`, `interrupt`, `resume`, `stop`,
  `events`, `export`, `import` and `erase`
- `project ls` and `conversation search`
- `ai`, `mcp`, `skill` and `devcontainer render`

Without either, `session ls` to `events`, `project ls` and
`conversation search` ask this machine's installation, and the default
connection if there is none here. The other commands work on this machine's
installation whatever `--endpoint` says, but refuse a `hub://` one.

### A hub

```sh
cxz hub login [--token-file F] [--hub-ca-file F] ORIGIN   # keep an access token
cxz hub nodes [--format table|json] [ORIGIN]              # your nodes, and their targets
cxz hub logout [ORIGIN]                                   # forget the token here
```

Uses your nodes on a [hub](web.md#using-your-nodes-from-the-command-line) with a
personal access token, without a route to them. Available on Windows and Linux.

`login` asks for the token, or reads it from stdin or `--token-file`. There is no
flag for the token itself, which other programs could read there. It is tried
before it is kept, in `STATE/hub-logins.json`. `HTTPS_PROXY` and `NO_PROXY` are
honoured; `--hub-ca-file` verifies the hub only, not an `https://` proxy.
`logout` does not revoke the token; do that in the hub's settings.

A node's target is `hub://HOST[:PORT]/NODE`, with its name or id. Give it to
`--endpoint`, or name it in `settings.jsonc`:

```jsonc
"connections": { "box": { "target": "hub://cxz.example/box" } }
```

Everything listed [above](#which-commands-reach-another-machine) works through a
hub except `session import`, which is refused. So are, in the TUI:

- `/terminal` and signing an account in
- attaching a file from your machine
- `/@redact`, since the hub reads what it forwards

Use a direct connection or the browser for those. `project up`, `account`,
`github sync` and the other commands about one machine have to run on it.

On the manager host:

```sh
cxz expose up [--listen 0.0.0.0:7349]       # background mutual-TLS relay
cxz expose down
cxz expose status [--format table|json]
cxz expose ca                               # the installation root, for a client to pin
cxz expose sign --label NAME                # sign a certificate request from stdin
cxz expose revoke SERIAL
cxz expose --token-file FILE --listen tcp://127.0.0.1:7349   # foreground plaintext relay
```

`expose up` runs a relay container that accepts only certificates this
installation signed and has not revoked; the root's private key stays with the
manager. An enrolled client connects with `mtls://`, and an SSH connection
enrolls itself on first use. See [remote access](remote.md#mutual-tls-on-your-own-network).

See [remote access](remote.md).

## Destructive

```sh
cxz session erase --yes SESSION
cxz purge --dry-run
cxz purge --yes [--groups containers,projects,state,tools,networks,local]
```

`session erase --yes` permanently deletes one session and its history, profile,
attachments, published memory and resource record. It stops the agent first.
`purge` deletes the whole installation, credentials included. Both require
`--yes`; only installation-wide purge supports `--dry-run`. Session visibility
is a client filter, not a recoverable server deletion. See
[projects and sessions](projects.md#deleting-a-session).

## Development

```sh
cxz manager serve [--agent /path/to/claude]
```

A foreground server, for developing cxz itself. Not how you install it.

## Internal entry points

Commands beginning with `_`, plus `wisp`, are internal: cxz invokes them inside
containers. They are not a supported interface and their arguments change without
notice.

## Web gateway (Linux host)

```sh
cxz web up                          # create or reconfigure the background gateway
cxz web down                        # remove the container; configuration and token stay
cxz web status [--format table|json]    # also how it stands with its hub
cxz web serve                       # foreground, for developing cxz itself
cxz web join [--token T | --token-file F] [--hub-ca-file F] [--print] HUB_ORIGIN
```

`web up` with nothing configured writes `STATE/web.json` and `STATE/web-token`
and serves `http://127.0.0.1:7350`. Browsers treat a loopback origin as secure,
so that path needs no certificate and no trust store. Serving any other address
requires an `https` origin with `tls_cert` and `tls_key`; a plaintext gateway is
refused on an address a network can reach.

`web join` exchanges a hub's one-time join token for this gateway's attach
credential, saves it in `STATE/web-hub-token` and sets `hub` in the web
configuration. It restarts nothing; run `cxz web up` afterwards. The token is
read from stdin unless a flag gives it. It works once and for minutes, so
`--token` on a command line is acceptable. `--print` writes only the credential
to stdout and changes nothing on this machine. It honours `HTTPS_PROXY` and
`NO_PROXY` as attaching does; `--hub-ca-file` verifies the hub only, not an
`https://` proxy. See
[attaching a machine to a hub](web.md#attaching-your-own-machine-to-a-hub).

All of them accept `--config`, and `up` and `serve` also accept `--listen`,
`--origin`, `--tls-cert`, `--tls-key` and `--access-token-file`, overriding
`STATE/web.json`. `status` reads the file alone, since an override would
describe something other than what is running. See [web.md](web.md) for
authentication, update behaviour and supported operations.

### Client connections

```sh
cxz connection ls [--format table|json]
cxz connection enroll NAME                  # obtain this client's certificate over SSH
cxz connection enroll --csr NAME            # ...or print a request to sign by hand
cxz connection enroll --certificate F --ca F NAME
cxz connection check NAME                   # dial the relay now and report what answered
cxz connection forget NAME                  # delete the local certificate
cxz connection tunnel [--local-port 7350] [--remote-port 7350] NAME
```

Available on Windows and Linux. Listing is local and shows the effective default;
tunnelling uses the saved SSH connection and binds only client IPv4 loopback.
Ctrl+C closes the foreground tunnel without stopping server work. Ports must be
1–65535. A tunnel to a loopback gateway needs no certificate: both ends are
`127.0.0.1:7350`, so the origin already matches. See
[remote access](remote.md#inspect-connections-and-tunnel-a-port).
