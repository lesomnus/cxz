# Accounts and authentication

An **account** is an agent authentication profile — a Claude or Codex login cxz
keeps for you. It is not a cxz user or tenant. cxz has no notion of users.

```sh
cxz account add codex personal
cxz account add --name "Company Codex" codex work
cxz account login work
cxz account ls
cxz backend ls          # which agent/auth combinations exist
cxz binding ls work     # which projects this account is bound to; metadata only
```

Registering an account does not log it in. The two are separate steps, and
`account ls` shows both.

Auxiliary AI tasks — summaries and next-message suggestions — authenticate
separately. See [auxiliary AI](auxiliary-ai.md).

## Sessions are isolated from each other

Each session gets its own agent configuration directory, HOME, cache and temporary
directory. Two sessions in the same repository — even on the same account — cannot
see each other's login or configuration.

cxz does not create worktrees and does not coordinate edits. Two agents in one
workspace will happily edit the same file.

**Refresh tokens are never copied between sessions or projects.** Host credentials
are never imported implicitly: if a session has no login, it fails rather than
falling back to `ANTHROPIC_API_KEY` or whatever is in your environment.

**Being logged in to Claude or Codex on the host does not log cxz in.** cxz does not
use, read or change `~/.claude` or `~/.codex`. Each login is made through cxz, once
per account on each installation, or once per session for a Claude account set to
that. The same account on another machine is logged in there again.

## The two login shapes

| | Once for the account | For each session |
|---|---|---|
| Backend | `brokered-access-token` | `project-local-oauth` |
| Default for | new Claude and Codex accounts | Claude accounts registered before this was a choice |
| Claude | a token from `claude setup-token`, valid for a year | a browser login; short-lived, refreshed in the session |
| Codex | a central login; short-lived tokens are supplied | a login in the session |

**Codex** logs in once per account. The manager then supplies access tokens to the
projects that account is bound to. Central OAuth login and refresh are delegated to
the official Codex binary; cxz implements no OAuth endpoints of its own. Codex can
also be set to `project-local-oauth` explicitly. Starting a session with an account
that has no central login is refused with `FailedPrecondition` and the reason
`CENTRAL_LOGIN_REQUIRED`, naming the account by its alias
and saying how to log it in: with `cxz account login ACCOUNT` or on the account's page
in the browser, which the refused start links to. `cxz session new` asks first, and
makes nothing for an account that is not logged in. That holds for a new Claude account
too, until its token is saved. A session of an account that logs in per session
gives `PROJECT_LOGIN_REQUIRED` instead, which a login for that session satisfies.
The browser answers that one with the login dialog and raises no error alert for it.

### Claude: one token for the account

On a computer with a browser and Claude Code, run `claude setup-token` and approve
it with the Claude account to use. Then give the token it prints to cxz:

```sh
cxz account add claude work
cxz account login work           # paste the token; it is not shown
cxz account status work          # "Token set, added on DATE"
cxz account login work           # again: replaces the token
cxz account logout work          # removes it here
```

In the browser it is **Log in**, **Replace token** and **Log out** on the account's
page. On another machine it is `cxz --endpoint NAME ai login work`. Line breaks a
terminal put into the token are taken out.

What Claude Code documents about this token
([authentication](https://code.claude.com/docs/en/authentication#generate-a-long-lived-token),
[environment](https://code.claude.com/docs/en/env-vars),
[errors](https://code.claude.com/docs/en/errors), read on 2026-12-27):

- It is valid for one year, belongs to the subscription of whoever approved it, and
  needs a Pro, Max, Ultra, Team or Enterprise plan. It cannot be refreshed: make
  another one before the year is over. cxz shows the date it was added, and does not
  ask Anthropic whether it is still valid.
- `claude setup-token` needs a browser, prints the token to the terminal and saves
  it nowhere. That is why cxz asks for it and does not run the command itself.
- With it Claude Code cannot open Remote Control sessions or fetch the connectors
  of claude.ai. MCP servers that are configured locally work.
- It goes before a login that is saved in the configuration directory.
- How to revoke one is not documented, nor what it looks like. cxz refuses an API
  key and what is plainly not a whole token, and nothing else.

**Where it is.** The Manager keeps it in its state, in a file only its own user
can read (0600 in directories of 0700), as it keeps a central Codex login. It is
not encrypted. When a session starts, its supervisor fetches the token with the
capability its project was given for this account, and adds it to the environment of
the Claude process as `CLAUDE_CODE_OAUTH_TOKEN`. It is not written into the
workspace, the project's state or the session's configuration, is in no command
line, and is not in what cxz records. MCP servers, terminals, tasks, lifecycle
commands and everything else cxz starts for a project do not get it, and Claude
Code documents that it does not pass it on to a Bash command or hook.

**What that does not protect.** The agent in a session *is* the process that has the
token, so it can read it, for example from `/proc`. So can whatever runs as the
same user in the project's container, which can also ask for it as the supervisor
does. The token is not limited to the session or project and stays valid
after both are gone. cxz takes it out of what Claude prints before recording it, when it is
there as one piece; Claude Code's own transcript in the project's state is not
changed, and an exported session contains that. Use an account that logs in per
session for a repository you do not trust.

**When it is refused.** An expired or revoked token does not stop a session or
start it over. Its turn fails, and the chat and the browser say that the account needs a
new login. Log in to the account again, then restart the session.

**Replacing and removing.** Running sessions keep the token they were started with until
they are restarted. Removing it from cxz does not make Anthropic refuse it.

[Auxiliary AI](auxiliary-ai.md#authentication) and the model list use the account's
token too.

### Claude: a login for each session

```sh
cxz account add --auth-backend project-local-oauth claude untrusted
```

Every session, including those sharing one account, then keeps an independent
login, whose short-lived token is worth nothing for long outside it.
Creating a session interactively opens the login flow. A session left without
completing it stays in the list as not started, however it was created and on
whichever machine; start it to be asked again, or erase it. On the command line that
is `cxz session resume SESSION` on a terminal, or `cxz session erase --yes SESSION`.
Without a terminal `cxz session new` refuses such an account before it makes anything. To log in again later, stop
that one session and:

```sh
cxz account login --session SESSION_ALIAS ACCOUNT
```

### Changing how a Claude account logs in

```sh
cxz account set --auth-backend brokered-access-token work    # one token
cxz account set --auth-backend project-local-oauth work      # each session
```

The account's page has the same as a button next to **Authentication backend**.

- **Accounts from before this keep a login for each session.** Updating cxz changes
  nothing for them until you change the account.
- Sessions follow when they next start. Those that run keep what they have.
- Going to a login for each session removes the account's token here first. The
  sessions then ask for a login of their own. One that had such a login before still
  has it, and uses it again.
- Going to one token leaves the logins of existing sessions where they are, unused.
- A project whose container still runs an older cxz refuses such an account, and
  says so. Restart the project.

How a Codex account logs in is fixed when it is registered. API keys are not
supported.

## An alias is a label; the pin is what makes it mean an account

cxz keeps no list of which provider account an alias stands for. A project-local
OAuth login goes to the provider's own consent page, and when the browser is
already signed in to an account that page approves it without offering a choice.
So choosing a different alias does not choose a different account: the login can
land on the same one, and the session then spends the very limit it was moved
away from.

`Account.login_identity` closes that. The first login writes down which provider
account it reached, as an opaque token — no address, organization or subject, so
it reveals nothing the rest of the resource does not. Every later login for that
account has to reach the same one, or it is refused while its credential is still
in staging, leaving the account exactly as it was.

Changing accounts on purpose is therefore two steps, and the first one is saying
so:

```sh
cxz account unpin ACCOUNT
cxz account login --session SESSION_ALIAS ACCOUNT
```

The web says the same thing as a **Provider account** row on the account page,
with an Unpin button beside it.

Some cases are deliberately not refused. A brokered Codex account pins its subject
centrally instead, under its own lock, so this field stays empty for it. A token
made with `claude setup-token` does not say whose it is, so nothing is pinned or
compared for it. And a
Claude credential that carries no `accountUuid` — older releases wrote none, and
a refresh has been seen to leave it out — means *cannot tell* rather than
*mismatch*: the login is accepted and the pin is left alone, because the
alternative is that a provider change stops logins from working.

What the pin covers is the session login a person runs: the account it reaches
and the account the resource says. The auxiliary helper profile and the internal
`_account-login`/`_account-import` runtime commands write credentials without it,
the same way editing a credential file by hand does. They need a shell inside the
project container, so they are an escape hatch rather than a way to make this
mistake by accident.

## Retiring an account

```sh
cxz account retire ACCOUNT
cxz account restore ACCOUNT
```

Retiring takes an account out of use on this installation and erases nothing. It
sets `Account.retired` through `AccountService.Patch`, and restoring clears it. It
is not `Erase`, which removes the account's sessions as well.

A retired account cannot be chosen for something new:

| Refused | Where |
|---|---|
| A new session | `SessionService.Add`, `AuthBindingService.Add`; `cxz up` and `session new` before the project is started |
| A fork of its sessions, or a fork onto it | `SessionService.Fork` |
| A session switched to it | `SessionService.SwitchAccount` |
| A conversation imported or moved onto it | `SessionService.Import` |
| An AI task that is on | `InstallationService.SaveAgents` |
| A login | `ProjectService.SessionLogin` and `AuxiliaryLogin`, `AccountService.LoginInfo` |

The refusal is `FailedPrecondition` and names the account. `Status` still says
what is saved, with `can_login` false.

What the account has goes on. Its sessions are listed and read, and can be
started, resumed, exported and switched to another account. A saved login stays
and tokens are supplied to them as before. An AI task that was already
configured with it keeps running until it is turned off or given another account.
A session that needs a new login has to wait until the account is restored.

`account ls` shows a `RETIRED` column once an account is retired. The web's
lists mark it and do not let it be chosen; retiring itself is a CLI command.

## Backends and bindings

`Account.auth_backend` chooses the strategy — how login happens, what its scope is,
and who refreshes it. `Session.auth_binding` records the concrete association a
session actually uses. It is set at creation and changes only together with
the account, when the session's account is switched, or at a start after a Claude
account [changed how it logs in](#changing-how-a-claude-account-logs-in).

Existing accounts keep the backend they were registered with; changing the default
does not migrate them.

## Account and agent are fixed

The account determines the agent, so an explicit `--agent` that disagrees is
rejected. The agent is fixed for the life of a session; resume and container
recreation preserve both.

### Changing a session's account

`SessionService.SwitchAccount(ref, account)` rebinds a stopped session to another
account **of the same agent**. In the web UI it is **Change account** in the
session menu; a running session is stopped first, after confirmation.

The conversation stays with the session: its journal, settings and provider
history. Inside the session's own profile, the provider history folder —
`projects/` for Claude, `sessions/` for Codex, the same folder a fork copies — moves
from the old account's configuration directory to the new one, so the agent
resumes the same native conversation. Logins never move: a session on an account that logs in per session asks
for that login on its next start, exactly as a new fork does. Other
per-account files stay behind in the old account's directory.

The switch is refused while the session runs, has pending questions or queued
input, or when the new account's directory already holds provider history for
this session. Retrying an interrupted switch completes it. The session's
`account` and `auth_binding` edges change together and only through this call;
`Patch` and `Apply` still cannot change them. Usage is recorded with the account
the session had when it was produced: turns before the switch stay with the old
account and later ones count toward the new one. `Session.date_account_bound`
says when the account was last switched, and the web shows no remaining quota for
the new account from what the session measured before then.

### Forking onto another account

`SessionService.Fork` takes an account together with a project, which may be the
source's own, and makes the child there directly; nothing is switched. Without
them the child is on the source's project and account, and can be
[switched](#changing-a-sessions-account) like any other session. The web's fork
dialog asks for an account only when another project is chosen, so within a
project a fork onto another account is a fork and then **Change account**.

A fork and an import copy the source's measurements, so the new session's
`date_account_bound` says which of them are not its account's:

| How the session came to its account | `date_account_bound` |
| --- | --- |
| Fork on the source's account | The source's, or unset if it has none |
| Fork onto another account | When the child was made |
| Fork on the source's account, then a switch | When it was switched |
| Import, or the arriving side of a move | When the session was made here |

`session new` requires `--account`; the web has a picker.

## GitHub credentials

`cxz github sync` copies the host's current `gh` credentials into every running
project. Useful when you have added a scope — for instance `workflow` — and do not
want to re-authenticate in each session, since GitHub caps how many tokens an
account may hold.

`cxz install` and starting a project copy them too, and go on without them when `gh`
fails or does not answer in five seconds, for instance because the keychain is
locked: they print a warning, projects keep what they had, and `cxz github sync`
copies the credentials later.

## The same account on several installations

An account's UUID is made from its **profile key**, which also names where its
login is kept. Without being told, a Manager uses the alias the account was
registered under, or a random key when that one is taken. So one account
registered on two machines usually gets one UUID, but not after an alias was
renamed and used again on one of them.

Whoever keeps one set of accounts for several installations says the key instead:
`AccountService.Add` takes `profile_key`, and `Get` and `List` return it.

- It is 1–63 lowercase letters, digits or hyphens starting with a letter, because
  it names a directory. It is an identifier, not a secret, and never changes.
- Adding a key that is already there answers the account that has it, unchanged,
  whatever its alias is by now. Compare the answer and patch what differs.
- A key that belongs to an account of another agent, or a Codex account of another
  backend, is refused with `FailedPrecondition`. How a Claude account logs in is each
  installation's own choice, so there the answer may differ in it. An alias another account has is `AlreadyExists`.
- `Add` also takes `retired`, so an account can arrive out of use.
- A Manager from before this ignores the key and chooses its own. Its answer has
  no `profile_key`, which is how to tell.

No login travels with a key: each installation logs in for itself.

### Accounts kept at a hub

On a [hub of several people](plans/hub.md#accounts) a person keeps one set of
accounts, and the hub brings it to every node of theirs through the above. On a
node, that means:

- Alias, name, description, the pin and whether it is retired are the hub's. An
  account edited here is not overwritten: the hub shows a conflict, for its owner
  to decide. That goes for `cxz account unpin` and `cxz account retire` too; do
  those at the hub.
- How a Claude account logs in is chosen at the hub for nodes that get it from then
  on, and may be changed on each node, which is no conflict. The hub has no token and
  sends none: log in to the account once on each node.
- An account that is removed at the hub, or not to be used on this node, is
  retired here. The hub never erases one.
- One that is erased here comes back, without its sessions. Tell the hub not to use it here instead.
- An account registered here stays this node's own, until its owner has the hub
  keep it. That changes nothing about it here.
- A first login here also tells the hub which provider account it was, as the
  opaque pin. Logins themselves stay here.
- Removing the node from the hub leaves every account as it is.

Because it is the same account everywhere, its usage can be added up over the
nodes, in the browser (**Accounts**, **All connections**) and with
`cxz account usage --all-connections`. An account that is a node's own is not
added to one of the same name elsewhere: a matching alias does not make it the
same account. See [the rules](conversation-stats.md#one-account-over-several-servers).

## The accounts view

In the web UI, **Accounts** shows account cards with metadata, authentication,
recorded usage and listed sessions. The top add button opens a modal form.
Information and sessions share the left column; authentication sits above usage
on the right, with a square Erase action on its left.
The metadata's **Display name** and **Alias** values can be clicked to edit them.
Saving uses `AccountService.Patch` with the account UUID and its last-read
`date_updated`; conflicting edits are refused rather than overwritten. The agent
stays fixed, as does the authentication backend of a Codex account, and general `AccountService.Apply` writes
remain closed.

An alias is a public handle, not the authentication directory's identity. Renaming
it preserves the account UUID, existing sessions, login, grants, bindings and
auxiliary AI assignments. The Manager stores the immutable profile key on the
account itself. Reusing an old alias for a new account gives it a separate profile
and UUID.

Usage is the account's share of [managed telemetry](managed-telemetry.md): what
its sessions reported while they used it. It does not represent provider billing
or remaining quota, and it is unavailable while the telemetry store is not.
`cxz account usage` prints it for [every account](cli.md#usage-by-account).

`AccountService.Status(AccountRef)` describes local authentication readiness:
saved credentials present, login required, authentication busy, or a
session-scoped login. For a Claude token `date_added` is when it was saved. The
response contains no credentials and does not claim provider-side verification. Central Codex profiles enable **Log in** only when
needed. Project-local OAuth profiles have independent session credentials and
cannot truthfully report a single global logged-in flag.

`AccountService.Logout(AccountRef)` removes the central saved credential and
revokes its project and auxiliary token-supply capabilities. It preserves the
account's immutable identity pin and other profiles. Already-issued provider
access tokens can remain usable until their expiry; the operation does not
revoke a grant at the provider. Session-local login removal is not supported by
this account-scoped operation. The web UI confirms logout before executing it.

`AccountService.Erase(AccountRef)` permanently erases the account and every linked
session, including stopped sessions and sessions in other projects. Each session
uses the same runtime purge as `SessionService.Erase`: its conversations, owned
memory, attachments, agent profile, derived usage and auxiliary results are removed.
Account authentication, token-supply grants, auxiliary authentication volumes,
AI task profile assignments, bindings and registry rows are removed as well.
The account alias can be registered again. Project workspaces and shared resources
remain; files written in the workspace, bytes referenced by other sessions and
shared operational logs are outside session-owned cleanup.

The web UI explains the cascade in a confirmation modal. Cancellation performs no
erase. If cleanup fails, the account remains available to retry; completed session
erasures are not rolled back. The server serializes the cascade against new
session creation and authentication. This operation requires an updated Manager.

These RPCs and the account filter on `SessionService.ConversationStats` require
an updated Manager. Older servers show status as unavailable rather than guessing
that login is required or presenting all-account usage as one account's usage.

### On another machine

Every `cxz account` command but `login` works on the installation of a
[connection](remote.md), with `--endpoint NAME`. An account with one login, Claude or
Codex, is logged in there with `cxz --endpoint NAME ai login ALIAS`. A session of an
account that logs in per session is logged in on your terminal by [`session new`](cli.md#a-session-on-another-machine), or by
`session resume` when it is there and needs one.

Through a [hub](cli.md#a-hub), a CLI sign-in or roster app key can use the
account and session methods [granted to it](roster.md#bind-a-role). These can
include listing, adding, retiring or logging out an account, changing how a
Claude account logs in, and starting a session with a stored login. These
credentials cannot read or save an agent's login.

`cxz session new` and `cxz session resume` ask for the login of a session that has
its own on the terminal when it needs one, also over SSH and TCP connections. The project runtime runs the provider's own login and
creation is retried once with the same session profile.

## Host Git configuration

On the Linux Manager host, `cxz gitconfig sync` refreshes global Git settings in
all running project containers. No agent restart or project recreation is needed:
subsequent Git commands, including commands from isolated session HOMEs, read the
new settings. Stopped projects receive the saved snapshot at their next `up`.
`cxz up` also snapshots host settings automatically.

The snapshot reads `$XDG_CONFIG_HOME/git/config` (default `~/.config/git/config`)
and `~/.gitconfig` in Git's order, or `$GIT_CONFIG_GLOBAL` when set. Referenced
`include.path` and `includeIf.*.path` files are copied recursively, with include
paths rewritten to container copies. Conditions remain conditions: host-specific
`gitdir:` patterns may need adapting to container paths. Other path-valued options
(signing keys, hooks, executables and credential helpers) are copied as settings;
the referenced files/programs are not installed by this command.

Each project keeps an immutable snapshot in `/cxz/state/data/host-git`, selected
by an atomic `active.config` include from `/etc/gitconfig`. Unchanged snapshots
reuse their generation. Existing container system settings are preserved;
container global and repository-local settings can still override these defaults.
Earlier generations remain in project state so concurrent Git reads can finish.
This copies configuration, not the host Git credential store; `cxz github sync`
remains the separate command for GitHub CLI credentials.

Run the command on the remote Linux host when using a Windows SSH frontend. A
project that fails to sync is reported, while other running projects are still
attempted. No successful all-project message is printed on partial failure.
