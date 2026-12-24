# A hub of several people

Status: phase 1 (identity) is implemented on the server. There is no browser UI
for it yet, so a person can sign in only by opening `/auth/oidc/login`
themselves. Phases 2 and 3 are outlined here and not built.

A gateway that fronts other gateways ([web connections](web-connections.md)) is
already a hub, for one owner: whoever signs in reaches everything behind it. The
target is one hub for several people. Each signs in as themselves, registers
their own nodes, and sees only those. Refs cxz#387, cxz#407, cxz#408.

| Phase | What it adds |
| --- | --- |
| 1. Identity | Who a session is, and what somebody who is not an administrator may not reach |
| 2. Nodes | Each person's own nodes, joined with a one-time token and routed to their owner only |
| 3. Browser | Signing in with a provider, and adding a node, from the UI |

The whole of it is opt-in. A gateway whose configuration has no `identity` block
has one owner and behaves as it did before.

## Phase 1: identity

### Who somebody is

People sign in with one OpenID Connect provider. The shared access token stays,
unless turned off, as the way in for the first administrator and for a day the
provider is down.

A user is an issuer and a subject. The email and name are what the provider last
said; they identify nobody, but `admins`, `allowed_emails` and `allowed_domains`
compare the email, so those lists are only as good as the provider's word for
it.

So `email_verified` has to be true. False is always refused. A token without the
claim is refused too, unless `accept_unverified_email` is set: some providers,
Microsoft Entra ID among them, may send none along with an address nobody
proved. The option is for a single-tenant provider whose directory the operator
controls.

Users live in `internal/hubstore`, one SQLite file, `hub.db`, in the hub's
`state_dir`. It is apart from the Manager's databases because the Manager has
one owner and knows nothing of these people. Its schema is a list of steps; a
later phase appends one.

The access token is one built-in administrator, issuer `cxz:token` and subject
`admin`. No provider can name that user, since an issuer is a URL.

### Sessions

A session is still an entry in the gateway's memory with the same cookie,
twelve hours and cancellation of open streams. It now has a user. A restart
signs everybody out. One person may hold 128 sessions and a hub 4096. Whether
somebody is an administrator is read from the configuration when they sign in.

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
| `GET /auth/oidc/callback` | a session and a redirect, or a plain page saying why not |
| `GET /auth/status` | 401, or 200 with `id`, `email`, `name` and `admin` |

### What each user reaches

| | Nobody | User | Administrator |
| --- | --- | --- | --- |
| UI files, `/auth/*` | yes | yes | yes |
| The hub's own installation | 401 | 403 | yes |
| A connection in the configuration | 401 | 403 | yes |
| `ConnectionService/List` | the hub, as `hub` | the hub, as `hub` | the hub as `origin`, and its connections |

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

- A `nodes` table in `hub.db`: a UUID, an owner, a name that is unique per
  owner, and the hash of the credential the node attaches with.
- A signed-in user makes a join token: random, short-lived and good once. The
  node exchanges it for a bearer credential, which the hub keeps only as a
  hash. The node then attaches as a gateway does today (`internal/attach`).
- A node is addressed by its UUID. Names are per owner, so `/c/@name` can only
  be resolved for a known user, while `scopeConnection` resolves handles before
  the session is read. Resolving a name has to happen after it.
- `members.catalog` and `hub.remotes` are fixed at startup and read without a
  lock. Nodes come and go while the hub runs, so both become one registry behind
  a lock.
- `authorize` answers for the owner. Nothing else in routing or in the list
  decides, so a node appears in both by that one change.
- Removing a node or its owner's access must also end streams already open.

**An attached node trusts its hub completely.** It serves whatever arrives over
the connection it opened as its owner, so the hub's routing is the only thing
between one person and another's node.

## Phase 3: browser

Two facts this phase starts from:

- The shipped UI drops every row whose transport is neither `gateway` nor
  `origin` (`ts/src/shared/api/routable-connections.ts`). A signed-out hub is a
  single `hub` row, so it shows no sign-in at all, for the token either. Until
  this phase, open `/auth/oidc/login` directly.
- `/auth/oidc/login` must be reached with a link or by setting `location`, not
  with a form. The page's `form-action 'self'` also covers the redirect to the
  provider, and stops it.

What it adds:

- Sign-in rendered from `/auth/methods`, on a list whose only row is `hub`.
- Add, name and remove nodes; show who is signed in.
