# CLI reference

[`cxz chat SESSION`](#one-conversation) opens [the TUI](tui.md) on one session. Every
other subcommand prints its result and exits. `cxz` with no subcommand prints what
[`cxz session ls`](#listing-sessions) does, and on a terminal one line on how to open
a session.

`--help` is generated for every command and works without a running manager, as
does completion:

```sh
source <(cxz completion zsh)
```

Root help and completion group commands by purpose. **Resources** contains
`chat`, `project`, `session`, `conversation`, `account`, `binding`, the locally
configured `connection`, `auth`, and `hub`.
**Workspace** contains workspace lifecycle, web access, and configuration commands.
**Agents** contains `ai`, `mcp`, `skill`, and `backend`.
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
| `--session SESSION` | Without a subcommand, open this session's conversation as [`cxz chat`](#one-conversation) does: ID, alias or `CONNECTION::SESSION`. |
| `--state DIR` | Client and runtime state directory. Use the same one consistently. |
| `--format table\|json` | JSON preserves every field; table is for reading. On a terminal a table is cut to its width, except a message, which goes on on the next line; in a pipe or a file nothing is cut. |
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
cxz project resources PROJECT       # CPU and memory on Kubernetes; --requests and --limits change them, --apply says how
cxz project build [--dockerfile FILE] [--context DIR] PROJECT   # on Kubernetes: build the image from the workspace, restart on it
cxz project ls                      # owned and foreign projects
cxz project logs PROJECT            # provisioning output; alias, name, path or ID
cxz project shell PROJECT
cxz project exec PROJECT -- COMMAND...
```

`up` prepares and returns without creating a session or starting an agent.
A configuration that would be refused, or that is not [trusted](security.md#what-the-trust-check-sees),
stops `recreate` before the old container is removed.

`build` is for a [Kubernetes installation](kubernetes.md#building-images).
`--dockerfile` and `--context` are paths in the workspace; without them it builds
with what the project last built with, else `Dockerfile` and `.`.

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
cxz session ls [--project PROJECT] [--status STATE] [--all-connections] [--format table|json|tsv]
cxz session get ID
cxz session rename ID ALIAS
cxz session logs [--project] ID      # diagnostics and process logs
cxz session send ID "text"
cxz session cancel ID                # take back a message the agent has not taken
cxz session reply ID REQUEST_ID allow|deny [ANSWERS_JSON]
cxz session interrupt ID
cxz session resume ID
cxz session stop ID
cxz session events ID [AFTER_SEQ]
cxz session export [-o FILE] [--force] ID
cxz session import --project PROJECT [--account ACCOUNT] [--name NAME] [--alias ALIAS] FILE
cxz session move [--account ACCOUNT] [--erase-source] ID CONNECTION[::PROJECT]
cxz session move --finish ID         # let what arrived start when its source is gone
```

`--account` is required. With `session new`, `--name` and `--alias` are those of a
project it creates. They never rename one that exists: a different one is refused
before anything starts, and `cxz project set` is what renames. Sessions accept their
alias anywhere an ID is taken, and shell completion offers both. Completion does not
start `ssh`, so an SSH connection completes only once it is
[enrolled](remote.md#mutual-tls-on-your-own-network).

`send` into a running turn is not refused: cxz holds the message and reports
`queued`, then gives it to the agent at the first moment it can take one. Only
one message waits at a time — a second is refused while the first is still
waiting — and `session cancel` takes it back. `session get` shows what is
waiting. See [sending while the agent works](tui.md#sending-while-the-agent-works).

For `session reply`, `ANSWERS_JSON` maps question IDs to strings, for example
`{"language":"Go"}`.

`rename` changes the alias, the short name commands take. The title in lists is
[`ai title`](#auxiliary-ai)'s.

`logs` prints the session's recent
diagnostics and what its supervisor and agent wrote to stderr, and with `--project`
also the project runtime's log and its other sessions. The server makes this bounded
report when asked. Use `session events` to follow the conversation. A read-only
event subscription leaves an idle session eligible for automatic updates.

Event streams reconnect by cursor. Mutations are never retried blindly; these APIs
accept an idempotency key so retrying is your decision.

### A session on another machine

```sh
cxz --endpoint office session new --account work web
cxz session new --account work office::web
cxz session new --account work --name Shop office::/srv/shop   # a path on that machine
```

`WORKSPACE` is then the name, alias or ID of a project there, or an absolute path on
that machine, which becomes a project if it is not one. It has to be named: the
current directory is of this machine. `--config` is also an absolute path there.
Nothing of this machine is sent, neither its Git and GitHub settings nor its
devcontainer settings. `--model` defaults to this client's setting.

A session of a Claude account that logs in per session has
[a login of its own](accounts.md#the-two-login-shapes). On a
terminal the command shows the provider's URL; open it in any browser, paste the code
it gives, and press Enter. The code is not shown. `Ctrl+C` gives up, and the session
[stays, not started](accounts.md#the-two-login-shapes). Without a terminal, or with `--exit-on-error`, it is refused
before anything is made: run the same command on a terminal. Any other account, Claude
or Codex, is logged in once for the installation, so its sessions can be made from a script.

### Listing sessions

`session ls` puts the most recently active first: the last time
something was said or done in a session: a message, an answer, a tool, a question
or the end of a turn. Asking the provider for usage does not count, nor does
restarting, a refused resume, or being moved here from another installation.
A session without activity uses its creation time. **ATTENTION** says what the agent waits for a
person to do, `approval` or `question`; a request the session's permission mode
answers by itself is not shown.

| | |
|---|---|
| `--project PROJECT` | Only this project's: name, alias, path or ID. Repeatable. |
| `--status STATE` | Only `created`, `starting`, `idle`, `working`, `waiting_input`, `interrupted`, `stopped` or `failed`. Repeatable. The global `--state` before the command sets the state directory. |
| `--all-connections` | Every configured connection's sessions, as `CONNECTION::ID`. One that does not answer is named on stderr and the rest are listed. |

`--format json` keeps every field. `ref` is what the other commands take for the
session, and `updated_at` is in milliseconds, like `created_at`.

`--format tsv` is for `cut`, `awk` and pickers: one session per line, no header,
nothing shortened. Tabs and line breaks inside a value become spaces, and a value
that is missing leaves its column empty. New columns are only added at the end.

| | | |
|---|---|---|
| 1 | session | The ID, or `CONNECTION::ID` with `--all-connections` or a connection named by `--endpoint`. What `cxz chat` takes. |
| 2 | alias | |
| 3 | project | Its name, else its alias or workspace. |
| 4 | title | |
| 5 | state | |
| 6 | attention | `approval`, `question` or empty. |
| 7 | agent | |
| 8 | account | |
| 9 | activity | RFC 3339, in UTC. |
| 10 | connection | Empty where column 1 names none. |
| 11 | workspace | |

### One conversation

```sh
cxz chat SESSION
cxz chat --at SEQ SESSION            # open at an event, such as a search result's #SEQ
cxz chat work::SESSION               # on a configured connection
cxz --endpoint hub://cxz.example/box chat SESSION
```

Opens the TUI on that session. `Ctrl+D` leaves; the agent keeps running, and
[what you had not sent](tui.md#unsent-drafts) is there the next time. It needs a
terminal: from a script, use `session send` and `session events`.

A `SESSION` without a connection is looked for where `session ls` looks, and then in
the other configured connections. If several of those have it, it is refused with the
full names to choose from.

With [fzf](https://github.com/junegunn/fzf), choosing a session is one line:

```sh
cxz chat "$(cxz session ls --format tsv | fzf | cut -f1)"
```

or, showing only some of the columns and every connection:

```sh
cxz chat "$(cxz session ls --all-connections --format tsv |
  fzf --delimiter '\t' --with-nth 2,3,4,5,6 | cut -f1)"
```

### Moving a session

```sh
cxz session stop office::lamp
cxz session move office::lamp home::web
```

`move` takes a stopped session to a project of another
[connection](remote.md), direct or through a hub. The original can no longer be
started and stays as a record, listed as `moved`, unless `--erase-source` is given.
Interrupted, it leaves at most one session that can be started; run the same
command again to finish it. `--account` names the destination's account where the
two installations do not share one. A connection has to be configured by name; an
address is not taken for the destination. `--format json` prints `session`, `alias`,
`connection`, `ref` and `source_erased`.

What is carried, what is not and what happens on a failure is in
[moving a session](projects.md#moving-a-session-to-another-installation).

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
`--endpoint`. Without `-o` the file is `./SESSION.cxz-session`, named with the
session as it was given: `./lamp.cxz-session` for the alias `lamp`. An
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
These commands are not in the Windows client, whose only session commands are
`session ls` and `chat`. See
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
cxz chat --at SEQ SESSION                    # read on from a result's #SEQ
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
cxz account login ALIAS                        # Claude: paste a token from claude setup-token
cxz account logout ALIAS                       # remove the login kept for the account
cxz account set --auth-backend BACKEND ALIAS   # Claude: one token, or a login for each session
cxz account login --session SESSION ALIAS     # an account that logs in per session
cxz account ls
cxz account get ALIAS
cxz account status ALIAS
cxz account usage [--all-connections] [--from WHEN] [--to WHEN] [--format table|json|tsv]
cxz account retire ALIAS                       # nothing new uses it; its sessions stay
cxz account restore ALIAS                      # back in use
cxz backend ls                                 # available auth strategies
cxz binding ls ALIAS                           # project bindings; metadata only
cxz github sync                                # host gh credentials into projects
cxz gitconfig sync                             # refresh host Git settings in all running projects
```

Registering and logging in are separate. See [accounts](accounts.md). All but `login`
also work [on another machine](#which-commands-reach-another-machine). There, an
account with one login is logged in with `cxz --endpoint NAME ai login ALIAS`, and one
that logs in per session with each: `session new`, or `session resume` for one that is
there. [Which is which](accounts.md#the-two-login-shapes).

### Usage by account

`cxz account usage` prints what each account of an installation
[used](conversation-stats.md): tokens, finished turns and the cost that was
reported. It is available on Windows too, for connections.

| Option | |
|---|---|
| `--all-connections` | Add up every configured connection. Not with `--endpoint` or `CXZ_ENDPOINT`. |
| `--from`, `--to` | A day (`2026-10-01`, UTC), an RFC3339 instant or an age (`14d`). `--to` is not itself included. The last 30 days by default, at most 366. |
| `--format` | `table`, `json`, which also has the days, or `tsv` |

With `--all-connections`, an account that a [hub](#a-hub) keeps is one row over
its nodes. Any other is its node's own: two called `work` are two rows, and stderr
says so. An installation behind two connections counts once.

A connection that does not answer in 45 seconds, or has no usage store, is named
on stderr. Each account it may have is marked, as in `incomplete: 2 of 3 nodes`.
The command fails only if none answers.

`tsv` has no header. Its columns are the account's alias, name, agent, nodes, how
many of them are counted, of how many, input, output, cache read and cache write
tokens, turns, cost, `yes` if it is kept at a hub, and id. Numbers that are not
known, and a cost that nobody reported, are empty and not 0. In `json`,
`incomplete` and `missing` say the same for each account, and `not_counted` names
the connections.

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

`claude-model` and `codex-model` are this machine's. Without one, `session new`
starts from the installation's default; see [model defaults](settings.md#model-defaults).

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
cxz skill add DIR                           # store a local directory with SKILL.md
cxz skill add [--path DIR] FILE             # or what a zip or tar.gz has
cxz skill add [--path DIR] [--digest DIGEST] URL  # show what a URL has; with its digest, store it
cxz skill get [--to DIR | --zip FILE] NAME
cxz skill remove NAME
cxz skill enable [--project PROJECT | --session SESSION] NAME
cxz skill disable [--project PROJECT | --session SESSION] NAME
cxz skill inherit (--project PROJECT | --session SESSION) NAME
cxz skill repository [--project PROJECT] [on|off|inherit]  # what Claude is given of a repository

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
session's own decision (`--session`). With `--endpoint`, `skill add` sends a
directory or file of this machine there, and the Manager there fetches a URL. See [skills](skills.md) and [MCP](mcp.md).

## Auxiliary AI

```sh
cxz ai list
cxz ai models ACCOUNT
cxz ai login ACCOUNT                 # dedicated login; needs a terminal for another machine; not on Windows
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
account. `models` also answers before a login, with `needs_login` and what the agent
offers to anyone. `set` and `disable` name a kind, `models` and `login` name an account,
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
cxz docker prune                    # show the size of the build cache
cxz docker prune --yes              # remove what is unused of it
```

`prune` removes build cache only; images, containers and volumes stay. Without
`--yes` it shows the size, changes nothing and fails.

## What sessions record

```sh
cxz manager records ls
cxz manager records set KEY=VALUE...        # show what would change
cxz manager records set --yes KEY=VALUE...
cxz manager records set --yes work_detail=64 provider_reply=on
```

The installation's [limits](history.md#what-is-kept-and-for-how-long), as in the
settings of the web.

| | |
|---|---|
| `CATEGORY=MIB` | A category's size, 1 to 10240, `unlimited`, or `default` |
| `provider_stream=off`, `provider_reply=on` | Whether the two verbatim ones are recorded |
| `max-mib=MIB`, `raw-mib=MIB` | Scale default category sizes or set the default provider stream budget. Use `default` to reset either value. |
| `removal=on\|off` | `off` removes nothing at all |

Unspecified settings stay unchanged. Lowering a limit permanently removes
older records of that kind from sessions over the new limit. Without `--yes`
the command previews the change and exits with an error. After saving it lists
delivery failures and reports how many stopped projects will apply the policy
on start.

## Updates

```sh
cxz use                             # running version, channel, pin state (JSON)
cxz use @edge | @stable | vX.Y.Z
cxz use --unpin
cxz self-update [--ref REF] [--client-only]
cxz self-update status|check|enable|disable [--server]
cxz self-update mode --server [--hub ORIGIN] [self|hub|manual]   # who starts updates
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
cxz diag stats                      # per gRPC method: calls, failures, durations
cxz diag calls [--method METHOD] [--since DURATION] [--limit N]   # recent calls, oldest first
cxz diag capture [--for DURATION]   # keep every call for a while
```

`diag` reads what the manager recorded about the calls it served: the method, the
status code and the times, never a request or a reply. It asks this machine's
manager and is not available on Windows.

- `stats` has one row per method, busiest first: `calls`, `failed`, `in_flight`,
  `p50_ms`, `p99_ms` and `max_ms`. `failed` counts the calls that ended with a code
  other than `OK`, except a stream that ended `Canceled` because its client left, as
  when a browser tab is closed. The two percentiles are bucket bounds, so read them
  as "at or under".
- `calls` prints `at`, `method`, `code`, `elapsed_ms`, `waited_ms` and `waited_on`
  (what the call waited for, if it did). The manager keeps the last 4096 calls in
  memory, so a restart empties the list. `--method` takes the full gRPC name as
  `stats` prints it. `--since` takes a Go duration such as `10m` or `1h30m`; `14d`
  and `2w`, which other commands accept, are refused. `--limit` is the newest N,
  1 to 4096, and 100 by default.
- The manager also appends calls that failed, and unary calls that took 2 seconds
  or longer, to `logs/rpc.jsonl` in its state directory. `capture` makes it append
  every call for `--for`, 15 minutes by default and at most `1h`, and prints until
  when and the path of the file **on the manager's filesystem**. The window ends on
  its own; `--for 0` ends it now. The file is rotated at 4 MiB, with one previous
  file kept as `rpc.jsonl.1`. A stream that ended `Canceled` because its client left
  is not a failure, so it is written only during a `capture` window; `calls` lists it
  either way.

## Remote access

```sh
cxz --endpoint ssh://user@host
cxz --endpoint mtls://host:7349             # needs cxz connection enroll
cxz --endpoint tcp://host:7349 --token-file FILE
cxz --endpoint hub://cxz.example/box        # needs cxz auth login
cxz --no-enroll                             # never enroll or renew over SSH this run
```

### Which commands reach another machine

`--endpoint` (or `CXZ_ENDPOINT`), or a connection's name before a project or
session, as in `work::SESSION`, sends these there:

- `cxz` without a subcommand, and `chat`
- every `session` command
- `project ls`, `project set`, `project resources` and `conversation search`
- every `account` command but `login`, and `binding ls`. `account status` says there
  what is saved for the account, not for one session
- `docker status`, `up`, `down` and `prune`, and `manager records`. `docker up` uses
  the settings saved on that machine
- `ai`, `mcp`, `skill` and `devcontainer render`
- `self-update status --server`, for the version, revision and channel of that manager

`session new`, `project set` and `project resources` take `CONNECTION::PROJECT`. Only a connection's name goes
before `::`; an address such as `hub://HOST/NODE` goes in `--endpoint`. Without either, the
default connection is used where there is no installation on this machine; where
there is one, it is asked, except by `session export`, `import`, `move` and `erase`, `ai`,
`mcp`, `skill` and `devcontainer render`, which prefer the default connection. `chat`
also looks in the [other connections](#one-conversation).

The other commands that work on an installation, such as `project up` and `erase`,
`docker sync`, `account login`, `github sync`, `install`, `uninstall`, `purge`,
`manager serve` and `logs`, `diag`, `config files`, `edit share`,
`edit docker-compose`, `web` and `expose`, are about this machine's. `use` and `self-update` are about the cxz you run, on Windows too. They refuse an endpoint that is another
machine, also one from `CXZ_ENDPOINT`, rather than work here instead. `local://`
names this machine: with `CXZ_ENDPOINT` set, update this client with
`cxz --endpoint local:// self-update`.

### A hub

```sh
cxz auth login [--hub-ca-file F] [ORIGIN]      # sign in to a hub
cxz auth status [--json] [ORIGIN]              # how, until when and as whom
cxz auth logout [ORIGIN]                       # sign out, here and at the issuer
cxz hub nodes [--format table|json] [ORIGIN]   # your nodes and their targets
```

Use your nodes on a [hub](web.md#using-your-nodes-from-the-command-line) from
Windows or Linux, even if you cannot connect to them directly.

At a terminal, run `cxz auth login https://cxz.example`. It lists the ways the
hub's organization lets you sign in and asks for one: a password here, or a
browser on this machine or, with `--device`, on any other. `ORIGIN` may be left
out where this client is signed in to one hub. `cxz auth login --help` lists the
flags that answer each question ahead.

| To | Use |
|---|---|
| Approve a code in a browser elsewhere, as over SSH | `--device` |
| Sign in without a terminal to ask at | `--user NAME --password-file F`, or `--no-wait` and then `--wait SECONDS` |
| Limit the sign-in to some methods | `--allow /cxz.Hub/Nodes`, once for each. It needs an account app at the hub |
| Use a roster API key issued **for this app** (`rt_…`) | `--with-token`, which reads it from stdin |

```sh
cxz auth login --with-token https://cxz.example < /run/secrets/cxz-key
```

The holder needs `/cxz.Hub/Use`, and `/cxz.Hub/Nodes` to list nodes. A key's own
methods limit it further. One without `/cxz.Hub/Use` is accepted, and cannot be
asked whose it is. A sign-in the hub refuses is undone.

Exit codes of `cxz auth`: 2 for a wrong or missing argument, 4 when refused or not
signed in, 6 when the hub offers no such way, 7 when there is no answer yet, as
with a sign-in still to be approved.

`STATE/hub-logins.json` lists the hubs. Each has a private directory under
`STATE/hub-sign-ins/` with its sign-in or its key, which is sent to that hub and to
no other. No environment variable is read for a key. An access token is renewed
when needed, and only it goes to the hub. `cxz session events` and an open
conversation go on past the end of a token. If the issuer refuses renewal, sign in
again. A command that is running does not become somebody else who signs in
meanwhile.

What cxz v0.2 and earlier kept for a hub is never used. `cxz auth login` removes
it once you are signed in, and `cxz auth logout ORIGIN` removes it without signing
in. A device sign-in is also revoked at the issuer. An app key is not, and the
command says so.

`logout` ends the sign-in where it was made and removes it here. A key given with
`--with-token` is only forgotten: it remains valid until it expires or you revoke
it.

`HTTPS_PROXY` and `NO_PROXY` are honoured. `--hub-ca-file` verifies the hub.
The issuer and any HTTPS proxy use the system's own trust roots.

A node's target is `hub://HOST[:PORT]/NODE`, with its name or id. Give it to
`--endpoint`, or name it in `settings.jsonc`:

```jsonc
"connections": { "box": { "target": "hub://cxz.example/box" } }
```

Everything listed [above](#which-commands-reach-another-machine) works through a
hub, with these exceptions. The command says so when it meets one:

| Not through a hub | Instead |
|---|---|
| `session new` of an account that logs in per session | The browser or a direct connection: it needs a login, and an access token cannot carry one |
| `ai login`, and `session resume` of a session that needs a login | A direct connection, or on the machine |
| `session new --trust-config` | Trust the configuration in the browser or on the machine, then repeat without it |
| In a conversation: `/terminal`, attaching a file from your machine, and `/@redact`, since the hub reads what it forwards | A direct connection or the browser |

`project up`, `account login`, `github sync` and the other commands about one machine
have to run on it.

#### Updating the nodes of a hub

```sh
cxz hub update status [--format table|json] [ORIGIN]
cxz hub update start [--to VERSION] [--wait] [--config FILE] NODE
cxz hub update start --all [--to VERSION] [--wait] [--config FILE]
cxz hub update cancel [--all] [--config FILE] [NODE]
```

Has nodes that [agreed to it](updates.md#updates-started-from-a-hub) update themselves.
`--all` takes everybody's, one at a time, and stops at the first that fails. Without
`--to` it is the newest version of each node's channel. `--wait` follows until it is
over and fails if an update did.

`start` and `cancel` run on the hub's own Linux host, as its administrator, and need
`token_login`. Device sessions and app keys can only check update status. Use the hub in a browser to start or cancel an update remotely.
`status` works wherever you are logged in to the hub, on Windows too. `NODE` is a name
or an id; a name that two people use needs the id.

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
attachments, published memory and resource record, and this computer's
[unsent draft](tui.md#unsent-drafts) for it. It stops the agent first.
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
cxz web status [--format table|json]    # also what is saved and not applied, and the hub
cxz web audit [--tail 50] [--format table|json]    # who changed this host from a browser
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

`up`, `serve`, `status` and `join` accept `--config`, and `up` and `serve` also accept `--listen`,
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
