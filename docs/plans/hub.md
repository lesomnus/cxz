# A hub of several people

The hub serves one roster tenant. [Installation and role setup](../roster.md)
describes the operator's steps. This document records how the gateway enforces
those choices, routes calls to nodes and manages the state those nodes share.

A gateway that fronts other gateways ([web connections](web-connections.md)) is
already a hub, for one owner: whoever signs in reaches everything behind it. The
target is one hub for several people. Each signs in as themselves, registers
their own nodes, and sees only those. Refs cxz#387, cxz#407, cxz#408.

| Phase | What it adds |
| --- | --- |
| 1. Identity | Who a session is, and what somebody who is not an administrator may not reach |
| 2. Nodes | Each person's own nodes, joined with a one-time token and routed to their owner only |
| 3. Browser | Signing in with a provider, and adding a node, from the UI |
| 4. Hub-owned state | What belongs to a person is kept once at the hub and brought to their nodes: their skills and accounts |
| 5. Command line | Device sign-in, scoped roster app keys and `hub://` for the CLI and TUI |
| 6. Updates | Nodes that agreed to it update themselves when the hub says so |

The whole of it is opt-in. A gateway whose configuration has no `identity` block
has one owner and behaves as it did before.

## Phase 1: identity

### Who somebody is

Hydra verifies a browser sign-in through the roster Login App. The verified
`sub` is the roster holder ID. This ID owns the user's rows, even after a name
or email change. Only a verified address is displayed. The hub checks the
holder's standing and current app permissions with roster.

A local owner can enable a separate administrator login with the host token.
It has a reserved ID outside the space of roster holders. Enabling a directory
disables this login by default.

The hub initializes its current schema in a dedicated `state_dir`. Its database
keeps nodes, skill and account state, and update requests. There is no local
store of personal credentials or administrator privileges.

### Sessions

The gateway keeps browser sessions in memory for twelve hours. Each holder
can have up to 128 and the hub up to 4096. Signing out cancels open streams.
A restart signs everyone out of the hub.

### Signing in

`GET /auth/oidc/login` leaves for the provider with state, nonce and PKCE, and
`GET /auth/oidc/callback` comes back. What has to survive the trip is in a
cookie of its own, sealed with a key made at startup, for ten minutes. That
cookie is `SameSite=Lax`, because the provider returns the browser from another
site. The session cookie stays `Strict`, so the browser does not send it on the
navigation that follows the callback. That is why `return` accepts only pages of
the UI, which need no session to load.

payday ships a sign-in page (`auth/authoidc`), and it is not used: it mints
`authsession`'s session and cookie, while here the session table is what
cancels streams. The relying party is `go-oidc` and `x/oauth2` directly.

The provider is asked about itself at the first sign-in, not at startup. While
it does not answer, `/auth/oidc/login` is a 503 and the rest of the hub works.

| Route | Answer |
| --- | --- |
| `GET /auth/methods` | `{"token": bool, "oidc": bool}`, before signing in |
| `GET /auth/oidc/login?return=/path` | a redirect to the provider |
| `GET /auth/oidc/callback` | a session and a redirect, or an HTML page saying why not, with a link back |
| `GET /auth/status` | 401, or 200 with `id`, `email`, `name` and `admin` |

### Somebody who is not admitted any more

The hub checks `/cxz.Hub/Use` at sign-in and checks each operation against
the tenant-wide grants from `HolderService/Reaches`. The administrator grant
is `/cxz.Hub/Administer`. `SyncService/Watch` invalidates cached answers.
After reconnecting and periodically, the hub checks active holders again.
An invalidated session ends, including its live streams. Losing admission
also disconnects a holder's nodes and suspends them until admission returns.
A directory outage keeps undelivered requests pending. See the
[revocation rules](../security.md#several-people-on-one-web-gateway).

### What each user reaches

| | Nobody | User | Administrator |
| --- | --- | --- | --- |
| UI files, `/auth/*` | yes | yes | yes |
| The hub's own installation | 401 | 403 | yes |
| A connection in the configuration | 401 | 403 | yes |
| Their own node | 401 | yes | yes |
| Somebody else's node | 401 | 403 | 403 |
| `ConnectionService/List` | the hub, as `hub` | the hub, as `hub`, and their nodes | the hub as `origin`, its connections, and their nodes |

`transport: "hub"` says: an origin to sign in at, not an installation you can
use. A document navigation under `/c/` that a user may not follow is answered
with the hub's own page rather than 401, so that a bookmark can lead to signing
in; those files are the same for everybody and come from the hub.

`Payday-Identity` is derived from the user's id, and for a connection from the
user, the connection and the identity it reports. Two people using one browser
do not read each other's cache.

### Invariants kept

- A connection offered is a connection that resolves, now for each user.
  `browserAuth.authorize` is the one decision, and both the list and routing ask
  it.
- A connection's credential never reaches a browser, and a row carries none.
- `Host` and `Origin` are checked before anything else is looked at.
- The Manager's schema and API are unchanged.

### Invariants changed, with an `identity` block only

- [web.md](../web.md) said the gateway is one installation-owner capability. A
  session is now a user's, and only an administrator has that capability.
- [web-connections.md](web-connections.md) said the list is the same for
  everybody and is answered before login. Before login it is one row, and after
  it is the user's own.
- The same document let a path outside the known prefixes go to a connection
  without a session. Everything that reaches a connection now needs one, asking
  it for the list included.
- The gateway container had no writable mount. It has one: `state_dir`.

## Phase 2: nodes

A node is a gateway somebody attached to the hub. It has an owner, a UUID, a
name, and a credential of which the hub keeps the hash.

### Joining

1. The owner makes a node on the hub and gets a join token: 32 random bytes,
   good once and for 15 minutes.
2. `cxz web join` on the node's machine exchanges it at `POST /attach/join` for
   the attach credential, another 32 random bytes.
3. The gateway attaches with that credential as any attached gateway does
   (`internal/attach`). The hub looks its hash up to know which node it is.

The exchange is one transaction, so of several redeeming one token exactly one
gets a credential. Whatever is wrong with a token, the answer is the same 401.
Ten of those in a minute from one address get 429 until the minute is over,
apart from the count for access tokens.

Joining again is how a credential is rotated and how a lost one is replaced. A
new join token ends the one before it. Redeeming it replaces the credential and
drops the live attachment. Until then the old one keeps working, so asking for a
token by mistake disconnects nobody.

### Managing them

JSON on the hub's origin, with a session and the same `Origin` check as `/auth/*`.

| Route | Answer |
| --- | --- |
| `GET /hub/nodes` | 200 `{"nodes": [...]}`, the caller's |
| `GET /hub/nodes?all=true` | everybody's, each with `owner` (`id`, `email`); 403 unless an administrator |
| `POST /hub/nodes` `{"name": "..."}` | 201, the node with `join_token` and `expires` |
| `POST /hub/nodes/ID/join-token` | 200 `{"join_token", "expires"}`; the owner only |
| `PATCH /hub/nodes/ID` `{"name": "..."}` | 200, the node; the owner only |
| `DELETE /hub/nodes/ID` | 204; the owner or an administrator |

A node is `id`, `name`, `state`, `date_created`, and `date_joined` and
`date_last_attached` once there are any. `state` is `pending` until it first
joins, then `attached` or `detached`. It is `suspended` instead of any of these
while its owner is [not admitted](#somebody-who-is-not-admitted-any-more).
`kept_accounts` is on the caller's own nodes only: the profile keys of the
[accounts](#accounts) there that the hub keeps, or none as `[]`. `owner`
has a `name` when it has no email. Errors are plain text: 400 for a name that
cannot be in a path, 409 for a name that is taken or a 65th node, 404 for a node
that does not exist or is somebody else's.

Renaming holds a name to the same rule as making a node does. It changes the
name in `hub.db` and on the entry the hub routes by, which stays the same one:
the credential, a join token that is out, the attachment, requests under way and
the worker that brings it things all go on. The node is not told, and learns its
name only when it joins.

### Decisions

- **A bearer credential, not a certificate.** It is what attaching already uses,
  and TLS already proves the hub. A certificate would need an authority, renewal
  and revocation on the hub to say what one row in a table says.
- **A plain SHA-256 at rest.** The secrets are random, so there is nothing for a
  slow hash to slow down.
- **An administrator cannot open other people's nodes.** They can list and remove
  them, which running a hub needs. Being let into every machine is not part of
  that. It is a rule of the hub's routing, and not a protection from whoever
  runs the hub; see [security](../security.md#several-people-on-one-web-gateway).
- **Addressed by id, named per owner.** Two people may both have a `box`.
  `/c/@box/` is looked for among the asker's own.
- **Foreign is the same as absent**: 404 when managing, and 403 with the same
  words under `/c/`. An administrator, who can list every node, gets 403 for
  another's join token or name instead.
- **JSON, not a proto service.** The Manager's API is unaware of people, and
  these routes belong to the hub's sign-in. That can change when a second client
  needs them.

### Routing

Without an `identity` block handles resolve as before, against the
configuration (`scopeConnection`). With one, `browserAuth.scopeMember` reads the
session first and resolves against that user's catalogue. A handle outside it
stays on the path and is refused as an unknown one. This also changed phase 1's
answer to an administrator for a connection that does not exist, from the file
server's 404 to that same 403.

The connections of the configuration are fixed at startup. Nodes are in a map
beside them, behind a lock, loaded from `hub.db` and changed with it.

Taking a credential away happens in the store first, and the attachment is
dropped second. Attaching checks the credential again under the lock that
dropping takes, so a gateway that is just attaching cannot slip in between.
Suspending somebody has the same two steps under the same lock, and it is ordered
with signing in, so the last word about a person is what holds.
Streams through a dropped attachment end with it.

### Limits

- An address with the old name, `/c/@box/`, stops working when a node is
  renamed. One with its id does not. The browser that has the node open connects
  to it again under the new name.
- A name is checked against the configuration when the node is made. If the hub
  or one of its connections is given that name later, the configured one wins
  for whoever may reach both, and the node is missing from their list and
  routing. It stays in `/hub/nodes`, where it can be renamed or removed.
- The nodes of somebody who is suspended stay in `hub.db` until they are admitted
  again or an administrator removes them.

## Phase 3: browser

### Signing in

A list whose only place to sign in is a `hub` row is a hub. The UI keeps that row
apart from the connections (`useRouteHub` and `useRouteConnections` in
`ts/src/app/router.tsx`): it is where to sign in, and never something to open,
probe or put a project on. A gateway without `identity` has no such row and
signs in as before.

The sign-in page asks `/auth/methods`. With both ways on, the provider leads and
the token is behind **Use the administrator token**. The provider is a link to
`/auth/oidc/login?return=` with the address that was opened, because the page's
`form-action 'self'` also covers the redirect to the provider and stops a form.

An address that names a connection is not "not found" while nobody is signed in:
the list is nobody's yet.

### The list follows the person

The list is asked for again after signing in or out, after a node joins and
after one is renamed or removed. Only connections that changed are started or
stopped, so a second node does not interrupt work on the first. A list that
cannot be read leaves the known one.

The hub pushes nothing. While the nodes are on screen the UI asks for them every
5 seconds, and every 2 while somebody waits for a machine to join. A node that
joined and is missing from the list makes it ask for the list once, not in a
loop: a node whose name the configuration took stays missing.

### Nodes

**Settings → Connections** has the person's nodes, and for an administrator
everybody's (`ts/src/features/hub`). The workspace needs a connection and
managing nodes does not, so the same section is also a page of its own for
somebody with no nodes, or with none that is attached.

The token is told once, so its dialog closes only with its button, and stays
when the node it is for attaches behind it. A new join token is made only after
the dialog said what it will do. "Attached" after that means `date_joined`
changed: until the machine joins again the node is still attached with the old
credential.

### Limits

- The page a refused sign-in ends on is in English only, since the server knows no
  language setting, and its link leads to `/` rather than to the address that was
  opened. It never repeats what the provider or the address said.
- Signing in as somebody else in another tab is noticed for the nodes, but the
  name shown changes only with a reload.
- The dev server signs in with token files. It answers `/auth/methods`, and
  emulates neither a provider nor users and nodes. `npm run test:browser:hub`
  runs the UI against a real hub.

## Phase 4: state the hub owns

A machine somebody attaches is a worker. What describes the person and not the
machine should not have to be repeated on each one, nor be lost with one.

**The rule: what belongs to a user is the hub's, kept in `hub.db` and mirrored
onto their nodes. What belongs to a machine, or to work done on it, stays on the
node.**

| | Where | Why |
| --- | --- | --- |
| Skills | hub, mirrored | A person's way of working, the same everywhere |
| What describes an account: key, alias, name, description, agent, backend, pin | hub, mirrored | It is one account wherever it is used |
| Whether an account is used on a node | hub | It has to outlive attaching again |
| Which project or session sees a skill | node | It is about work on that node |
| Provider logins, account credentials | node | A secret; refresh tokens are never copied ([security](../security.md#credential-boundaries)) |
| GitHub tokens | node | A secret |
| The installation's PKI, client certificates, attach credential | node | They are that machine's identity |
| Projects, sessions, journals, uploads | node | Work, next to the workspace it was done in |

Moving another thing to the hub is a decision of its own, with this table. The
connections of the configuration belong to the hub and not to a person, so
nothing is mirrored onto them.

### Skills

A skill has an owner, a name unique among theirs, its files, a digest, whether it
is on by default, and a revision. The hub owns the contents and the default. The
digest is the node's own (`skillconfig.Digest`), so the two can be compared.

For each node and skill the hub keeps what it last gave (`applied_digest`), what
it last sent (`offered_digest`), what it found there in a conflict
(`node_digest`), and a status.

One worker for each attached node (`internal/webui/mirror.go`), which brings
accounts as well, lists the node's skills and does what is missing
(`skill_mirror.go`). It follows no events, so a node that was
away, an answer that was lost and a hub that restarted are one case. It runs when
the node attaches, after each change its owner makes, and every minute. It is not
part of accepting the attachment, and ends with it.

| The hub has | The node holds | What happens |
| --- | --- | --- |
| a skill | nothing | it is added |
| a skill | the same digest | it is recorded, and the default switched if it differs |
| a skill | what the hub last gave or sent | it is replaced |
| a skill | anything else | **conflict**: nothing is touched |
| a removed skill | what the hub last gave or sent | it is erased |
| a removed skill | anything else | **conflict**: nothing is touched |
| nothing | a skill | it is the node's own, listed as such |

What is sent is recorded before it is sent. A connection that ends in between
would otherwise leave the hub's own contents on the node, to be taken for
somebody's edit once the hub has a newer version. A replacement also carries the
`date_updated` the node listed, so an edit made in that moment is not lost.

### Calling a node

The hub calls `cxz.SkillService` on the node's Manager with Connect, over the
connection the node opened. The node serves whatever arrives there as its owner,
so nothing changed on the node. Reading has 30 seconds and a change 2 minutes,
because a Manager answers a change only after every running project got it.

| The node | What happens |
| --- | --- |
| refuses a skill | `failed` with its words, and the others go on. The same one is sent again after 10 minutes, at a change, or when it attaches again |
| does not answer | tried again after 5 seconds, then less often, up to a minute |

### Managing them

JSON on the hub's origin, as for nodes. Skills are looked for among the caller's
own only, for administrators too.

| Route | Answer |
| --- | --- |
| `GET /hub/skills` | 200 `{"skills": [...], "nodes": [...]}` |
| `PUT /hub/skills/NAME` `{"files": [{"path", "data", "executable"}], "enabled"}` | 204; replaces the skill whole. `data` is base64. Without `enabled` a new one is off and one that is there stays as it is |
| `PUT /hub/skills/NAME` `{"archive", "path", "enabled"}` | 204; the same out of a zip or tar.gz of at most 5 MiB, in base64. `path` is the skill's directory in it. For one that was sent ahead there is its `digest` instead of `archive`; with `packed` the archive is only how the files were sent |
| `POST /hub/skill-archives` with `Content-Type: application/octet-stream` and the bytes of an archive of at most 32 MiB | 200 `{"digest", "size"}`. It waits an hour, for this person, to be named by the digest; 413 for a larger one |
| `POST /hub/skill-archives` `{"archive", "path"}` or `{"digest", "path"}` | 200 with a `cxz.SkillInspection`: what an archive has, keeping none of it |
| `GET /hub/skills/NAME/archive` | 200 with a zip |
| `PATCH /hub/skills/NAME` `{"enabled": bool}` | 204 |
| `DELETE /hub/skills/NAME` | 204 |
| `POST /hub/skills/NAME/resolve` `{"node": ID, "use": "hub" \| "node"}` | 204; 409 when there is no conflict there |
| `POST /hub/skills/NAME/adopt` `{"node": ID}` | 204; 409 when the hub has one of that name, 503 when the node is not attached |

Each skill has `nodes`, with a `status` for each node that has joined: `synced`,
`pending`, `conflict`, `kept`, `failed` (with `error`), or
`detached` for one that gets it once it attaches. `erased` marks a skill that was
removed and is still on the nodes listed. Each node has `local`, the skills only
it holds, while it is attached. A gateway without `identity` has none of this.

### Decisions

- **Edited on the node means the owner decides, per node.** `use: "hub"` replaces
  or erases what was found there; if it changed once more since, that is another
  conflict. `use: "node"` stops bringing that skill to that node, and `use: "hub"`
  takes that back.
- **Deleted on the node is not a decision.** It is missing, and is added again.
  Remove it at the hub, or switch it off for a project.
- **Equal contents are the hub's**, whoever put them there. So removing a skill
  at the hub also erases it from a node that had the same one before, or that it
  was adopted from.
- **Adopting takes the default along.** A skill that is on at the node is on
  everywhere afterwards.
- **A removed skill is remembered while a node may hold it**, without its files.
  Making one of that name again continues the same row, so that a node which was
  away the whole time is still known to hold the hub's old version. If the hub
  never gave a node anything by that name, removing it leaves no conflict there.
- **Removing a node touches nothing on the machine.** Its skills stay, and are
  its own from then on. The node itself drops the mark that a hub brought them,
  when the hub answers that it does not know the node's credential.
- **The hub fetches no URL.** It is reachable for more people than a Manager is, and
  often stands where its public address is trusted. Adding a skill from a URL to one
  node and keeping that at the hub does the same.
- **A node checks what it is given.** The hub sends the contents' digest along, and
  a node that receives different contents stores nothing.
- **256 skills, 20,000 files and 256 MiB for each person**, which is what a node's
  library and a project take, so more could not be used anywhere. One skill has the
  node's [limits](../skills.md#limits). People share the hub's disk: the volume in
  `deploy/kubernetes/hub` is 1 GiB, which is enough for a few who keep that much.
- **A large skill goes ahead of its call.** Over 512 files or 2 MiB, the hub sends
  the node a zip with `SkillService.Upload` and names it by its digest.

### Limits

- `Erase` takes no version, so an edit made between listing a node and erasing a
  removed skill there is lost.
- A node with skills of its own can run out of room in its 256. The skill it
  refuses is `failed` with what the node said.
- There is no way yet to send a node's edit to the hub in one step when the hub
  has that skill already. Upload it, or remove it at the hub and adopt it.
- The browser uploads and downloads, but does not show the files of what the hub
  keeps, and there is no `cxz` command for it.

### Usage stays on the nodes

Usage is not state the hub owns, and the hub keeps none. A person's total is made
in their browser, which asks `ConversationStats` of each connection it can open
([usage of all connections](../web.md#usage-of-all-connections)), or by
[`cxz account usage`](../cli.md#usage-by-account). Refs cxz#413.

- The hub holds no ClickHouse credential and is in no query's path. A node that
  is away costs its own row, not the answer.
- One account over several nodes is one that the hub keeps, below. It has the same
  id on each, and a node answers for all of its accounts at once. Any other
  account is its node's own, also with the same alias or profile key.
- What the hub adds is which those are, as `kept_accounts` of a node. An adopted
  account has the key its node made of its alias, so its key does not show it. It
  is the keys only, and only for the caller's own nodes, where `Account.List`
  shows the same keys; so a token may read it as well, although `/hub/accounts`
  stays closed to one. See
  [the rules](../conversation-stats.md#one-account-over-several-servers).
- A node's id is made by the hub when the node is, and is not one the machine
  knows itself by. What tells that the hub's own installation is attached a second
  time as a node is the [installation ID](../installation.md#installation-id) each
  Manager reports. The browser compares them; the hub does not.

### Accounts

What describes an account is the hub's, and the account is the same one, with the
same UUID, on every node of its owner. Its logins are each node's own. Refs
cxz#405, cxz#433.

An account at the hub has a **profile key**
([accounts](../accounts.md#the-same-account-on-several-installations)), alias,
name, description, agent, backend, the pin of the provider account if one is
known, a revision, and the time it was removed. The hub makes the key, as `hub-`
and 32 hex digits, and it never changes. It is not made from the alias, because a
node uses the first alias of an account of its own as that account's key.

For each node and account the hub keeps what it last gave and what it last sent,
as for skills, but as the values and not a digest, so that a conflict can say what
the node has. Beside that is `excluded`, which its owner says and the worker never
changes. The worker is the one for skills (`internal/webui/account_mirror.go`):
accounts go first in each pass, and what one kind runs into does not stop the
other.

| The hub has | The node has under that key | What happens |
| --- | --- | --- |
| an account | nothing | added with the key |
| an account | the same | recorded |
| an account | what the hub last gave or sent | what differs is patched, with the `date_updated` that was listed |
| an account | anything else | **conflict** `changed`: nothing is touched |
| an account | an account of another agent or backend | **conflict** `kind`: the two can never be one |
| an account whose alias another account of the node's own has | either | **conflict** `alias`: nothing is touched, and it goes on by itself once either is renamed |
| a removed or excluded account | what the hub gave | retired |
| a removed or excluded account | nothing | nothing |
| a removed account | something the hub never gave, or was changed | left alone; the latter is a conflict |
| nothing | an account | the node's own, listed as such |

**The hub never calls `Erase`**, which takes every session of the account with it.
Its client for nodes has no such call, nor one to log in or out.

#### The pin

`login_identity` says which provider account a login has to reach. The first login
on any node sets it there, and the hub takes it up when it knows of none. The next
nodes have it before their first login, which is then held to it. A node with
another pin than the hub's is a conflict: two provider accounts under one name.
`unpin` at the hub clears it on every node, and the next login anywhere says which
it is. Unpinning on a node only is an edit made there, and so a conflict. The API
says only whether there is a pin.

#### Calling a node

The hub calls `cxz.AccountService`: `List`, `Add`, `Patch` and, for display only,
`Status`. Each node supplies its profile keys. A node that cannot report its
accounts receives no new account changes until the hub can read it again.

#### Managing them

| Route | Answer |
| --- | --- |
| `GET /hub/accounts` | 200 `{"accounts": [...], "nodes": [...]}` |
| `POST /hub/accounts` `{"agent", "alias", "name", "description", "auth_backend"}` | 201 `{"key"}`; without a backend it is the agent's default one, as on a node |
| `PATCH /hub/accounts/KEY` `{"alias", "name", "description", "unpin": true}` | 204; any of them, for a removed account too |
| `DELETE /hub/accounts/KEY` | 204 |
| `POST /hub/accounts/KEY/restore` | 204 |
| `POST /hub/accounts/KEY/exclude` `{"node": ID, "excluded": bool}` | 204 |
| `POST /hub/accounts/KEY/resolve` `{"node": ID, "use": "hub" \| "node"}` | 204; 409 when there is no conflict, and for `hub` when it is about an alias or another agent |
| `POST /hub/accounts/KEY/adopt` `{"node": ID}` | 204; 409 for a duplicate, 502 for a service failure, 503 when detached |

Another person's account or node is a 404, for administrators too. Each account
has `nodes`, with a `status` as for skills or `retired` or `excluded`; `login`
(`ready`, `login_required`, `session_scoped`, `busy`) while the node is attached
and has the account in use; and for a conflict its `reason` and what the node has,
`held`. An account that was just brought is `pending` until the node was asked about
its login as well.

#### Decisions

- **Removed means retired, and remembered.** `erased` marks such an account. It
  can be restored, and is then the same account everywhere. Its alias stays its
  own, since it still has it on the nodes: to use that for a new account, rename
  the removed one first. The 128 removed last are remembered. What nodes hold of
  an older one is their own again.
- **Excluding is not removing.** It is kept for the node whether or not that is
  attached, and only changes whether the account is in use there. Its other
  details still follow the hub.
- **Adopting changes nothing on the node.** The key it has becomes the hub's, so
  its UUID, sessions and login stay, and other nodes get an account with the same
  UUID. One that is retired there is excluded there, and in use elsewhere.
- **The same key on two nodes is one account.** Two nodes that each registered
  `work` gave it the same key without knowing. Adopting it from one makes the
  other's the hub's too if they agree on alias, name and description and do not
  name two provider accounts, and is a conflict otherwise.
- **Erased on the node is not a decision**, as for skills: it is added again.
  Exclude it there.
- **Retired on the node by hand is one**, and so a conflict. Excluding it there
  settles that.
- **64 accounts in use for each person.** A node has no limit of its own; this one
  is there because people share the hub.

#### Limits

- A pin, a login state and an edit made on a node are noticed within a minute, not
  at once.
- Two of the hub's accounts that trade aliases while a node is away wait for each
  other there (`failed`, saying so). Give one a third alias first.
- Using the hub's version where the node was bound to another provider account
  leaves the login that is there. The next login has to be the right one.
- An AI task that was set up with an account goes on after it is retired, as on
  any node.
- There is no `cxz` command for it, and logging in is done in the node's own UI or
  with its `cxz account login`.

## Phase 5: command line

A browser proves who it is with a cookie and the page's exact `Origin`. Nothing
else has either, so until this phase only a browser could use a node through the
hub, and a laptop's CLI needed a route and a certificate for each machine. Now it
needs the hub's address and one token.

### Access tokens

An interactive client reads `GET /auth/cli` and asks the issuer for a device
code. After approval it sends a signed access token for the hub's audience.
A script can present a roster API key issued for this application. The hub
intersects the key's grants with the holder's and applies its optional node
scope. A browser session manages the holder's keys via roster's relay.

| Route | Answer |
| --- | --- |
| `GET /hub/tokens` | Only this holder's keys for this app |
| `POST /hub/tokens/begin` | A handle, user code, verification URL and polling interval |
| `POST /hub/tokens/poll` | A pending or refused response, or the approved key once |
| `DELETE /hub/tokens/ID` | Revoke the holder's key and end its live requests |

### What a token is accepted for

Send a device token or app key in the Authorization header with the Bearer
scheme. The caller needs no cookie. An Origin header must match the hub if sent.

| Request | |
| --- | --- |
| `GET /hub/nodes` | the caller's nodes, with the keys of the accounts the hub keeps there |
| `GET /hub/updates` | [the versions and updates](#phase-6-updates) of the same; starting and cancelling are 403 |
| `POST /cxz.ConnectionService/List` | the catalogue |
| `POST /c/HANDLE/cxz.*Service/*`, `payday.*` | a call to a connection |
| `POST /cxz.*Service/*`, `payday.*` | a call to the hub's own installation |
| Terminals, logins and editors: `ProjectService/Terminal`, `SessionLogin`, `AuxiliaryLogin`, `Editor`, `EditorTunnel` | 403 |
| `ProjectService/Start` or `Check` with `trust_config`, or that the hub cannot read | 403; trusting is for a person who was shown what is asked. A browser may |
| `InstallationService/SaveEngine`, `SaveDevcontainer`, `SaveSharedFiles`, and `StartEngine` with a spec | 403, as for a browser; see [security](../security.md#what-a-browser-or-an-access-token-cannot-set) |
| Everything else, among it the UI, `/auth/*`, files, and changing nodes, skills, accounts or tokens | 403 |

What the caller may reach is the [same table](#what-each-user-reaches) as in the
browser. The list is of what is accepted, so a route added to the hub is refused
to tokens until somebody adds it here.

- With a token in the request a cookie is not looked at. It neither widens what
  the token may do nor decides who is asking.
- A stream ends on expiry, revocation or loss of the required grants.
- A node-scoped key sees only the named node and cannot use administrator
  privileges. The browser alone can manage keys.

- Ten wrong tokens in a minute from one address are answered with 429 until the
  minute is over. This is counted apart from signing in, and the same wrong token
  counts once, so that a client left running with a revoked one does not shut out
  whoever shares its address.
- Host audit entries identify holders and credential IDs without recording
  bearer secrets.

### The client

The [CLI](../cli.md#a-hub) keeps logins in a private index. Only the local
client sees refresh credentials. A `hub://HOST[:PORT]/NODE` target names the
connection without including credentials. The client uses Connect over the
hub's authenticated HTTP route.

| Kind of call | Through a hub |
| --- | --- |
| One request, one answer | yes |
| An answer that is a stream: `Watch`, `Events`, `Rows`, `Search`, `AuxEvents`, `Export`, `Paths`, `Download`, notifications | yes |
| A request that is a stream: `Session.Import` | yes, up to 2.75 GiB; every other request ends at 8 MiB |
| Streams both ways: terminals, logins, the editor's tunnel | no, and refused to a token as well |

### Decisions

- **No new tunnel.** What the gateway serves the browser is enough for
  everything but the bidirectional calls, and those are refused anyway.
- **No terminal from a remote CLI.** A token is a file on a laptop, and may be on
  a CI machine. The browser's terminal is unchanged.
- **`Export`, `Import` and `Move` are accepted with a token.** They match the
  pattern above, and give a token nothing new: `Events` reads the same
  conversations and `Erase` removes them. The logins a moved session needs stay
  refused.
- **A hub is not a confidential link.** It is TLS to somebody who reads what they
  forward, so `/@redact` is refused over it, as over plaintext TCP.
- **A command that means this machine refuses a hub's node** instead of quietly
  acting here. Which ones is in [the CLI reference](../cli.md#a-hub).

### Limits

- File uploads through `/attachments/` are browser-only.
- Logging out revokes device credentials at the issuer and removes local
  state. A reusable API key remains active until its holder revokes it or
  its lifetime ends.

## Phase 6: updates

[Updates](../updates.md#updates-started-from-a-hub) has what it does and
[security](../security.md#updates-started-from-a-hub) what it hands out. Refs cxz#496.

The hub keeps requests in `hub.db` and brings them to the node over its attach
connection, at `/attach/updates` of the node's gateway, which answers there only what
came through a hub. The gateway passes them to its Manager, which decides, keeps the
request in its state and carries it out with the rollout that updates by itself.
The hub asks for the state until it is final.

### Decisions

- **The Manager decides, not the gateway or the hub.** What the hub checks before is for
  the page only.
- **Consent is for one hub**, by its origin. Another hub that a machine attaches to later
  has not been agreed to.
- The host stores one explicit mode. In `hub` mode it accepts requests from
  the consenting origin on a dedicated path outside the Manager RPC routes.
- **24 hours.** Long enough for a laptop that is closed overnight, short enough that a
  forgotten request does not surprise anybody.
- **A sequence stops at the first failure or refusal**, so that a bad release stays on
  one machine.
- **Only nodes that joined.** Gateways that the hub's configuration dials have no owner
  and no attach connection, and are not listed.
