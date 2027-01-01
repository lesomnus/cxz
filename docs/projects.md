# Projects and sessions

A **project** is a registered workspace directory plus the container cxz owns for
it. A **session** is one conversation inside that project, with its own agent,
account, configuration and history.

Removing containers removes neither. After `down`, the project remains in `cxz project ls`;
run `cxz project up PROJECT` to show the project again.

## Lifecycle

```sh
cxz project add --name "My Web App" --alias web .   # register; no container
cxz up .                                            # prepare the container
cxz session new --account personal .                # start a conversation
cxz down .                                          # remove containers
cxz project up web                                  # recreate and resume
cxz project recreate --yes web                      # rebuild from configuration
cxz project recreate --yes @all                     # rebuild every running project
cxz project erase --yes web                           # permanently remove this project
```

What survives what:

| | Containers | Writable layer | History | Volumes | Registration |
|---|---|---|---|---|---|
| `down` | gone | gone | kept | kept | kept |
| `project up` | new | new | kept | kept | kept |
| `project recreate` | new | **gone** | kept | kept | kept |
| `project erase --yes` | gone | gone | **gone** | owned project volumes **gone** | **gone** |
| `uninstall` | kept | kept | kept | kept | kept |
| `session erase` | kept | kept | **gone for one session** | kept | kept |
| `purge` | gone | gone | **gone** | **gone** | **gone** |

`up` prepares and returns — it never starts an agent and never replays an old
prompt. Use `Ctrl+R` in the TUI or `cxz session resume` to continue a conversation.

Files that exist only in a container's writable layer die with the container.
`recreate` detaches any editor attached to the old container.

`recreate @all` applies a configuration change everywhere — a new shared Compose
override, a new default devcontainer, a new image — without naming each project.
It targets the **running** owned projects only, in workspace order, and prepares
each without opening a session, so nothing that was down comes up and no agents
are started. Run it without `--yes` first: it lists exactly which containers it
would replace and how many projects it is skipping, and does nothing else. If one
project fails to rebuild, the others are still attempted and the command reports
which failed; retry that one by name.

A project whose own configuration reaches the host, by a mount outside its
workspace or by raised privileges, does not start until somebody has
[trusted it](security.md#what-the-trust-check-sees). This goes for starting an
existing container too. An access token can start it afterwards, and cannot trust it.

`cxz up` prints provisioning checkpoints to stderr — configuration, resources,
image build, hooks, agent installation, runtime readiness — with long steps
repeating every ten seconds. It is stage reporting, not a percentage. `--format
json` keeps stdout clean.

A start belongs to the Manager once it is accepted. Closing the browser tab,
pressing `Ctrl+C` or reaching the client's own deadline ends the waiting and not
the start: it runs to its end, and the project then shows that it runs, or the
reason it failed. The same holds for replacing a container after an image build
on Kubernetes, and for `stop`, `down` and starting a session.

- Asking again while a start runs joins it, and both get its answer. A start that
  asks for something else (another configuration, agent or trust answer) waits
  its turn.
- `cxz project stop` and `cxz down` interrupt a start or image build that is
  running, then stop or remove what it had made. So does erasing the project.
- A start or image build is given up after two hours, a stop or removal after
  fifteen minutes, and a session's start after thirty minutes.
- An automatic update waits for a start that is running. If the Manager itself
  stops, it interrupts the start and records the project as `interrupted`; start
  it again.

`recreate` is a removal followed by a start, and the client asks for the second.
A client that leaves during the removal leaves the project without a container;
start it to finish.

## Several sessions in one project

A project can run several sessions at once, with the same account or different ones,
and the same agent or different ones. cxz sets no limit on their number, on Docker or
Kubernetes. Each has an agent process of its own, and stopping one leaves the others
running. One session runs once: starting it while it runs starts no second agent.

They run in the project's one container and edit the same workspace files. cxz does
not create worktrees and [does not coordinate edits](accounts.md#sessions-are-isolated-from-each-other).
Stopping, recreating or removing the container ends all of them.

`cxz session stop` ends one session's agent. Sessions you are not running stay
resumable indefinitely.

## Names and aliases

Projects have a display **name** and a short unique **alias**. Sessions get an
alias too.

Default project names come from the directory. Aliases are derived: short names
stay short, multi-word names become initials (`my-web-app` → `mwa`), long single
words are truncated, and collisions get a stable suffix. Existing aliases are never
reassigned behind your back.

Explicit aliases are lowercase letters, digits and single hyphens, and are
case-normalised. A duplicate is rejected.

```sh
cxz project set --name "Production Web" --alias prod web
```

Session aliases are random three-to-seven-letter English words, globally unique.
`cxz session rename SESSION ALIAS` changes one; custom aliases
are three to seven lowercase letters. Erasing a session frees its alias and permanently deletes its
journal and stored data. The word pool is finite — exhaustion is reported rather than silently
falling back to numbers.

Project arguments resolve in order: exact ID or path, then alias, then an
unambiguous display name. Display names may contain spaces and need not be unique.

Renaming changes nothing about identity — not the project, not the session, not the
container.

## Icons

A project may carry an **icon** so it can be told apart at a glance wherever it
is listed — the sidebar, the project picker, the search filter. Pick one on the
project page; `None` returns it to the generic project glyph.

The icon is a label, not a field. It is stored in the project's `labels` map
under `icon`, as the name of a glyph the web knows how to draw (`leaf`,
`rocket`, `cube`, …), and cxz never reads a meaning out of it: it is how a
client chooses to show the project and nothing in the server depends on it. A
name the web does not recognise is treated as no icon rather than as an error,
which is what makes an older build, a hand-edited row and a newer palette all
safe. `labels` is the same map Memory and Task carry, at the same field number,
for presentation values of this kind.

The palette is deliberately small, and chosen for distinct silhouettes at 16px:
two icons nobody can tell apart in a sidebar are one icon. Storybook →
**Foundations / Icons / ProjectPalette** shows the set.

Like a description, an icon lives only in the resource record — the project
registry does not carry it — so it survives renames, restarts and container
replacement, and is lost only if that record is rebuilt from the registry.

## Data commands

Table output by default, `--format json` for scripts:

```sh
cxz project ls
cxz session ls                       # also --format tsv, for pickers
cxz chat SESSION                     # opens the conversation
cxz session get ID
cxz session send ID "text"
cxz session reply ID REQUEST_ID allow|deny [ANSWERS_JSON]
cxz session interrupt ID
cxz session resume ID
cxz session stop ID
cxz session events ID [AFTER_SEQ]
cxz session export [-o FILE] [--force] ID
cxz session import --project PROJECT [--account ACCOUNT] FILE
cxz session move ID CONNECTION[::PROJECT]
```

Event streams reconnect by cursor. Mutations are never blindly retried; session
APIs accept an idempotency key so you can retry them yourself safely.

## Inside a project container

Inside an owned project, `cxz` and `cxz session ls` are scoped to that project
only. No manager socket and no credential directory is mounted there — an agent
cannot reach your other projects or accounts.

## Moving a session to another installation

```sh
cxz session stop office::lamp
cxz session move office::lamp home::web
cxz session resume home::NEW-ALIAS          # asks for its own login
```

`office` and `home` are [connections](remote.md) of the cxz you run, direct or
through a [hub](cli.md#a-hub). The project has to exist at the destination and be
running; it is not made or moved for you. Without `::PROJECT` the connection's
only project is used. The conversation goes from one installation to the other
through your client, which stores none of it, and neither does a hub.

The session has to be stopped first: a running one is refused, and there is no
live migration. One that never started has no conversation to move.

1. The destination takes the whole conversation, checks its digest, and holds the
   new session: it is listed as `arriving` and cannot be started.
2. The source makes sure it is still what was copied and is marked `moved`. It can
   be read, exported, forked and erased there, and no longer started or written to.
3. The destination lets the new session be started.

**So at most one of the two can be started, whatever goes wrong.** Until step 2
that is the one at the source; from step 3 it is the one at the destination. In
between it is neither, until the same command is run again.

| If it stops | The source | The destination | Run the same command again |
|---|---|---|---|
| While copying, or the copy is damaged | Usable | Nothing | Copies it again |
| After copying | Usable | Held | Sends it again, is answered with the copy that is there, and goes on |
| After copying, and the source was used since | Usable | Held | Copies it as it is now, and erases the old copy |
| After the source was marked | A record | Held, and whole | Releases it; nothing is copied again |
| While erasing with `--erase-source` | A record | Usable | Erases it |

If the source is gone for good while the destination still holds the session,
`cxz session move --finish home::ALIAS` lets it be started. That does not ask the
source, so be sure the session is not used there any more.

The record at the source is kept, with its login and everything it had.
`--erase-source` erases it once the move is finished, as `session erase` does; it
can be given to the same command later.

Which account it continues under is not guessed. An account with the same identity
at both ends, which one kept at a hub has on all its nodes, is used by itself.
Otherwise name one of the destination's with `--account`: two accounts with one
alias may be different people's. A move never makes an account there.

### With a file

```sh
cxz --endpoint office session export -o lamp.cxz-session lamp
cxz --endpoint home session import --project web lamp.cxz-session
cxz --endpoint home                                  # open it, log in, check it
cxz --endpoint office session erase --yes lamp       # then remove the original
```

This is a copy, for when no client reaches both installations. Neither session
knows of the other, and both can be started. The source is only read, and a damaged
file, a lost connection or an interrupted command leaves no session at the
destination. The destination checks the file's digest itself before it makes
anything of it.

If the connection is lost after the whole file was sent, the session may have been
made. Run the same command again: the same file with the same project, account,
name and alias is the same request, and is answered with the session it already
made, as that session is now. To make another session from one file, ask for a
different `--name` or `--alias`. Once the session is erased, the same command
makes it anew.

For an export the source has to be settled, as for a fork: no turn running, no pending approval
or question, no queued message. Stopped sessions are fine and their project does
not have to be running. The destination project does.

### What moves and what does not

The same goes for `move` and for a file:

| Carried | Not carried |
|---|---|
| The recorded conversation, with its sequence numbers, times and response references | The provider login |
| The provider's transcript for this conversation, its subagents and the agent's memory files | Other conversations in the same profile |
| Title, model, effort and permission mode | The alias; `import` takes one with `--alias`, and otherwise there is a new one |
| Which account it ran on: alias, name, agent, login type and which provider account it is pinned to | Attachments, workspace files, shared memory, tasks, and skill, MCP and auxiliary AI settings |
| | The container, the project, and trust in its devcontainer configuration |
| | The rest of the provider's configuration folder, such as its settings and its login |

What is taken from the provider's folder is a list of what is wanted, not of what is
left out: the transcript named after this conversation, the folder named after it,
and the `memory` folder. Paths in the conversation stay what they were, so files the
agent remembers may be elsewhere or missing at the destination.

An archive is held to limits: 4,194,304 events in 512 MiB, and 20,000 provider files
in 2 GiB. `move` also refuses a single record over 8 MiB, which `export` can still
write to a file. The destination's own
[limit for records](history.md#what-is-kept-and-for-how-long) applies once the session runs there. An archive of
a newer version is refused.

**The login never leaves.** The session continues under the destination's
account, which has to be logged in there: per session for an account set to that
(`cxz account login --session SESSION ACCOUNT`, or the prompt `cxz session resume` and the browser
show), otherwise once per installation. Whether a provider accepts
another account resuming a transcript is **untested**.

The file is not encrypted. It holds everything that was said, including anything
secret that was typed or printed in the conversation, and is written readable by
its owner only.

The new session has an identity of its own. Where it came from is recorded in it:
the source's session, run and project, and its installation. That is the
`fork_boundary` event after the copied history, which `cxz session events` shows.

**Kubernetes projects are not supported yet**: their sessions can be neither
exported, imported nor moved. The browser cannot move a session either: it cannot
send a conversation as a stream over HTTP/1.1. Both installations need a Manager
with this feature, which `move` asks before it sends anything, and the destination
project a runtime with it.

## Deleting a session

`Session.Erase` permanently deletes one session and its owned data. In the CLI:

```sh
cxz session erase --yes lamp
```

The web shows a confirmation dialog.
Erasure stops the agent, then deletes its conversation, profile and credentials,
provider transcript, published memory, attachments and registry record. Workspace
files, the project, shared accounts, attachment bytes referenced by another
session and log lines elsewhere are retained. Erasure runs from the host client;
an agent inside a project cannot erase the history it can read.

`Stop` retains the session and its data. Display filtering belongs to the client:
`Session.List` and `Watch` include every unerased session, including stopped ones.
There is no server archive/restore state or `listed` field. Existing hidden
sessions are returned by the API after upgrade without deleting their retained data.

`Erase` accepts a session reference and returns whether it erased a resource.
Repeated calls for an already absent resource succeed without deleting anything
else. Cleanup failures retain the resource for retry. The old `Purge` and
`Restore` RPCs and `session purge` command are removed. Upgrade clients, Manager
and project runtimes together: an older client's `Erase` now means permanent
deletion too. Public session erasure has no dry-run endpoint.

## Purge

`cxz purge` deletes a whole installation — every conversation and every credential.

```sh
cxz purge --dry-run                                  # list what would go
cxz purge --yes                                      # delete all categories
cxz purge --groups containers,projects,state --yes    # or some of them
```

Groups: `containers`, `projects`, `state`, `tools`, `networks`, `local`. Omitting
`--groups` means all of them.

Run it from the host, with native cxz servers and agents stopped. Containers are
removed before volumes, and ownership labels are rechecked as it goes — a partial
failure keeps the installation locator so you can retry.

What Compose made for this installation's projects carries Compose's labels
instead of cxz's. Purge takes it by the Compose project name cxz gave it
(`cxz-<owner>-<project>`): the projects' networks, and the volumes the built-in
devcontainer declares, which are each project's `command.history` and the Go
caches `cxz-go-cache-mod` and `cxz-go-cache-build`. The caches are one for the
machine. They go only if a project of this installation created them and no other
container uses them; otherwise they are reported and stay.

Never removed: your workspace sources, your personal Claude and Codex login
directories outside cxz, the `cxz` binary, shared images and build caches, volumes
that only your own Compose files declare, and any other Docker resource cxz did
not label. In the state directory, `share/`, `devcontainer/`,
`docker-compose.yaml` and files cxz does not know are reported and left alone.

Purge does not touch other cxz installations and does not revoke tokens at the
provider. **Back up before running it.**

## Permanently removing one project

On the manager host, run `cxz project erase --yes PROJECT`. Without `--yes` it only
says what would be deleted. Flags come before the project argument.
Unlike installation-wide `cxz purge`, `cxz project erase` targets one project.
Use an alias, runtime ID, unambiguous display name, or workspace path. Archived
projects can also be removed by ID or path without bringing them up again.

Removal stops the project's agents by removing its owned containers, then deletes
its cxz-owned volumes and dedicated networks, and the shell history
(`command.history`) the built-in devcontainer keeps for it. It also removes project/session
registry rows, related audit records, cached conversations, memories and snapshots
inside the project volume, attachment references, derived summary/suggestion
content, project MCP/skill overrides, and project token-supply grants.

Host workspace sources, global accounts and logins, global MCP/skill definitions,
other projects, the shared workspace network, shared Docker engine/images/build
cache, and unlabelled user-managed volumes/networks are preserved, those that only your own
Compose files declare among them. Docker resources
must have both matching `cxz.owner` and `cxz.project` labels, or for the shell
history and the project's Compose network the Compose project name cxz gave it. Foreign endpoints or
volumes still in use cause an error; fix the reported conflict and repeat the same
command. Cleanup is not atomic: some containers or volumes may already be gone,
but registration remains available for retries until cleanup succeeds. Small
content-free guards can remain to reject late events/auxiliary work.

Versions before this one left the shell history volume behind. One of a project
that is already gone stays until `cxz purge`, or until you remove it yourself:

```sh
docker volume ls --filter label=com.docker.compose.volume=command.history   # look for cxz-<owner>-<project>_command.history
docker volume rm NAME
```

Registering the same directory after successful removal starts a fresh project;
old sessions and memory do not return. Existing backups are unaffected. This is
logical deletion, not secure erasure of free disk blocks.
