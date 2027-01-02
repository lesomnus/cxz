# Web client

A browser client served from the same origin as its RPC endpoint. It operates
existing sessions in the installed local Manager, and is not a replacement for
every TUI or CLI feature.

The session panel keeps the current session highlighted. Its scrollbar shows
only a handle while the panel is hovered, with no visible track or arrow buttons;
revealing it does not change the list width.

The conversation starts directly at the transcript without a title bar. The
terminal toggle sits immediately to the left of Send in the composer toolbar.
The selected session's identity remains in the session panel; narrow layouts
use browser history to return to the session list.

The composer toolbar has a Stop response button and a monospace elapsed clock.
Click twice within three seconds, or press Escape twice within the same window,
to interrupt the current turn through SessionService/Interrupt. This keeps the
agent session available for another message. A single action arms confirmation;
holding Escape does not confirm, and switching sessions or completing a turn
clears it. Menus and preview cards retain their own Escape handling.

The clock follows the latest snapshot and native live events, independently of
historical scrolling. It starts at the recorded input, continues through approval
waits and steering, and resets when the turn finishes. Reconnection preserves a
known start. If retained history lacks the turn's start, it measures from first
observation instead. `ElapsedTime` is a reusable display; unused leading digits
are dimmed without changing the text width.

When the message starts with a slash and the caret is at the end of its first
line, the text area offers fuzzy command suggestions. The selected suggestion
occupies the same line as the native caret, with neighboring commands above and
below it. The overlay follows the editor's text width, padding and line height;
it excludes the line-number gutter and scrollbar and never changes composer
height. Up/Down browse suggestions while keeping the typed query and caret in
place. Right accepts a suggestion as one undoable edit. Escape dismisses the
suggestions before the turn-interrupt shortcut; blur, composition and moving
away from the query hide them. Suggestions are enabled only for the session
composer, leaving question answers as ordinary editable text.

The overlay has vertical inset around its rows and a dark translucent backdrop
with Gaussian blur. The tint lightly darkens the blurred content rather than
concealing it. Padding extends the surface without shifting the selected
line. The backdrop occupies its own layer below the native textarea so the caret
remains visible; applying a filter to the whole overlay would change that stacking.

The catalog contains `/model`, `/effort`, `/compact`, `/download` and Claude's
`/context`, plus model and effort values reported by the provider. Local commands
`/memory`, `/usage`, `/background`, `/aux` and `/@redact` open resource controls
without being sent to the agent. Submitting a
bare model/effort command opens the existing picker; submitting a value uses the
same setting path as that picker, including resetting an explicit effort before
a model change. Suggestions remain visual until accepted, so an unaccepted hint
cannot silently replace submitted text. [Web/TUI parity](web-parity.md) describes
the resource views, input assistance, queued messages and remaining interfaces.

Inside a single-backtick span, a path beginning with `/` or `~` offers file and
directory hints from the session's project container. Up/Down browses; Tab or
Right accepts. Directories continue completion, and a file leaves the existing
closing backtick and surrounding message intact. Fenced code, bare paths, selections
and IME composition do not trigger lookups. Parent listings are briefly cached,
so refining a filename filters locally rather than issuing a request per character.
The same hints work in `/download <path>`, including workspace-relative arguments.
This command downloads a regular file using ProjectService.Download and the
browser's save behavior without sending an agent prompt. Quoted paths with spaces,
absolute paths and container-user home paths are supported.

While it runs, a line below the composer shows the file, the percentage and the
received and total size, and **Cancel download** ends it. One download runs at a
time and the composer waits for it; approvals and the interrupt button do not. A
transfer that receives nothing for 30 seconds fails, and the Manager ends any
download after 30 minutes. A failed or canceled transfer saves no file and keeps
the command for retry; leaving the session cancels it. The browser holds the whole
file until it is complete, so its memory and storage limit the size.

Web path access remains scoped to the owned project container and its remote user.
File previews retain their frontend size limit; downloads use the full file stream.

The browser shares project and session inventories across navigation. Each
connection starts one Watch per resource type. A one-row List first checks
access and can immediately show an empty or single-row catalog. The Manager
marks the final snapshot page with `snapshotComplete`, even for an empty
catalog. A refresh keeps the previous rows until the full replacement arrives.
A missing snapshot page times out after ten seconds. A rejected subscription
shows its error and a disconnected stream reconnects with backoff. Signing out
cancels both subscriptions.

Empty List or Watch filters cover all unerased resources. Explicit filters can
narrow the list by project or account. The browser filters stopped sessions.

On plaintext HTTP origins, Connect streams travel over authenticated
`/rpc-stream/` WebSockets to keep the browser's HTTP/1.1 connection pool
available across tabs. On HTTPS, WebKit uses secure WebSockets for `Watch` and
`Listen`. Two nodes can keep six of these requests open, enough to block later
calls in WebKit even over HTTP/2. Other HTTPS calls, including downloads, use
fetch. The socket carries Connect headers, messages, errors and trailers to the
same handler. Closing a subscription or signing out cancels its RPC.

The conversation renders messages, tool activity and actionable notices.
The composer toolbar shows the current run's active provider-reported background
jobs beside the elapsed time. Its border lights progressively as jobs are added
and softly drifts and breathes while work remains active, including after the
foreground response finishes. Click the count for background task details.
Unknown telemetry is a dash rather than a guessed zero. The initial state comes
from Session.Background; background events update it without browser polling,
with snapshot refreshes on reconnection and return to the tab. Ordinary
tool launch results do not count as background jobs or mark them completed.
Claude supplies native task telemetry. For Codex, the supervisor queries the
experimental `thread/backgroundTerminals/list` API after thread loading, command
activity, and periodically while the session is connected. It combines paginated
results and publishes changed snapshots through the same Background API and
Watch stream, shared by all browser windows. A successful empty list means zero;
unsupported APIs or failed reads remain unavailable without failing the turn.
Codex counts its reported background terminals, not arbitrary operating-system
processes or subagents. Background task `command` contains executable text;
`description` contains the provider's human-readable explanation, when supplied.
Codex terminal snapshots supply a command without a description. The web menu
shows descriptions as plain text and otherwise highlights the command, keeping
its full text on hover. When both fields exist, the description is shown and the
command remains available on hover. Replaying a snapshot keeps each field
as recorded. See the
[official App Server documentation](https://learn.chatgpt.com/docs/app-server#clean-background-terminals).

Permission requests that resolve automatically before the display grace period
remain in the journal without flashing an approval card above the composer.
Initial loading and reconnects reconcile native history before publishing pending
requests: the catalog can lag the journal, and transcript projections can omit
approval resolutions. A new agent run or fork boundary clears prior-run requests.
Unresolved requests still become actionable cards; human questions appear
immediately. While one waits, a line above the editor says what **Allow** and
**Deny** in the toolbar decide: the tool, and its command, path or arguments, with
how many more are waiting. Long text is cut in the middle so that both ends show;
line breaks appear as `⏎` and control or text-reordering characters as `�`. Hover
or focus the buttons for the whole request. Fixed-width UI text shares the `--ui-font-mono` token, including the
elapsed timer and background count. Terminal and editor defaults resolve that
same token, with explicit editor font preferences taking precedence.

Pending Question answers use `Connection.questionDrafts`, backed by the same
tab-local `SessionDrafts` storage as the composer. Selected options, free-text
answers, paste/file chips and the active question step survive navigation and
reload. Records are scoped to the connection, session, agent run and request ID;
a changed question definition starts a fresh draft. Ready attachment paths are
restored without another upload. Password-field values are excluded. A successful
Reply clears that request's draft, including confirmed cancellation; failed
replies keep it available. Sign-out clears these drafts with the composer drafts.

Ctrl+Shift+V (Cmd+Shift+V on macOS) pastes clipboard text directly into the
composer, keeping it expanded instead of converting it to a chip or uploading
it as a file. This explicit text paste also bypasses automatic secret-chip
conversion. Native selection replacement and undo/redo are retained, with the
existing 1 MiB paste limit. Ordinary paste keeps its automatic chip behavior.
Ctrl+Backspace removes a chip as one unit, including when the caret follows
trailing spaces. Ctrl+Z and Ctrl+Shift+Z undo/redo chip insertion and deletion,
preserving the original pasted contents and ordinary text-editing history.

Protocol `raw` records, quota/model polling and internal control acknowledgements
remain in the journal but do not appear as conversation rows. Usage snapshots
still drive composer indicators, and turn-completion events still supply response
metrics. A successful completion represented by a loaded final response is shown
in that response's footer rather than a separate `turn_end completed` row.
Failures, interruptions and completion notices without a matching loaded response
remain visible.

Tool executions stay at their original transcript position. The call, associated
approval, streamed output and result are grouped by run and native execution ID
into one status row, like the TUI. Shell wrappers are shown as the shell name and
the script it runs. Click the row for input, output, result and approval records
in an overlay attached below the selected task. The selected summary's exterior
grows and gains a border while its text and measured row height stay unchanged.
Details emerge from beneath that summary, follow it while scrolling, and close
if the summary leaves view. Click the same summary again, press Escape, or click
an empty transcript side margin to dismiss. The card has no separate Close button;
its height stays within the conversation and long content scrolls internally.
Unrelated approvals and questions retain their existing answer controls;
orphan output/results at a loaded-history edge
remain inspectable until their call is loaded.

History paging follows the rendered content, including after viewport changes.
Short pages containing mostly protocol traffic automatically load older pages
until the pane has reading room, without requiring a scrollbar first. The initial
tail is fetched through the session snapshot; near-edge paging follows the reading
direction rather than alternating both ends. Cache trimming prefers conversation
and tool records over internal traffic, retains fetched pagination boundaries and
keeps metadata separately. Row measurements and viewport changes preserve the
reader's position or keep the latest response in view when following.

## A browser on this desktop

On the Linux Manager host, with the Manager already running:

```sh
cxz web up
```

With nothing configured that writes two files and prints where to go:

```
Generated ~/.local/state/cxz/web-token
Generated ~/.local/state/cxz/web.json
cxz web up: cxz-manager-web · http://127.0.0.1:7350
Open http://127.0.0.1:7350 and sign in with the token in ~/.local/state/cxz/web-token
```

There is no certificate to make, no hostname to pick and no trust store to
touch, because **a loopback origin is already a secure context**: Chrome and
Firefox give `http://127.0.0.1` the same treatment as HTTPS, including the
`__Host-` session cookie this gateway signs in with. The bytes TLS would have
protected never reach a network.

`127.0.0.1` rather than `localhost` is deliberate. `localhost` resolves to `::1`
first on many systems, and an SSH tunnel binds IPv4 loopback only, so the one
spelling works in both places.

Plaintext is confined to that case. An `http` origin must name a loopback
address, and a gateway with no certificate is refused on a published address a
network can reach — `cxz web up --listen 0.0.0.0:7350` fails rather than putting
an unencrypted gateway on your LAN.

## Developing the UI against the installed Manager

On the same host as cxz, start the gateway, then run Vite from the checkout:

```sh
cxz web up
cd ts
npm ci
npm run dev
```

The command starts Vite at `http://127.0.0.1:5173/` and Storybook at
`http://localhost:6006/`. Ctrl+C stops both; if either process exits, the other
is stopped too. Use `npm run dev:app` to start only Vite.

UI edits use Vite HMR; API calls, editor connections
and terminal WebSockets are proxied to the installed gateway. This uses real
projects and sessions, including real sends and decisions.

File bodies pass through the authenticated attachment proxy to the Manager's
private raw HTTP handler. [Attachment data path](attachment-data-path.md)
documents the path and the measured CPU/allocation improvements.

Vite terminates `/rpc-stream/` locally and forwards the Connect HTTP stream to
the installed gateway, so this development path also works with older gateways.
Restart Vite after changing its gateway plugin; a browser reload starts the new
transport. `playwright.dev.config.ts` exercises simultaneous windows against
this actual local development bridge.

The dev server reads `STATE/web-installation.json` first, so gateway address and
token-path overrides from the last successful `cxz web up` are respected. It
falls back to `STATE/web.json`. `STATE` follows `CXZ_STATE`, `$XDG_STATE_HOME/cxz`,
then `~/.local/state/cxz`, like the CLI. To explicitly select another configuration:

```sh
CXZ_WEB_CONFIG=/absolute/path/to/web.json npm run dev
```

To develop against several installations at once, list them as connections
and the dev server serves each under `/c/@NAME/` and `/c/<connection UUID>/`,
signing in to each itself and keeping their sessions out of the browser. The
first entry is the default when opening `/`. Unprefixed API paths still reach it
for existing development clients. See
[web connections](plans/web-connections.md#허브-게이트웨이가-연결을-든다-6단계-대신-택한-길).

Each entry accepts an optional `id` UUID. When omitted, Vite derives the ID
from the referenced config file's absolute path. Set `id` explicitly to keep
UUID bookmarks valid when moving a gateway config or when several entries
reference the same config file.

```sh
CXZ_WEB_CONNECTIONS=/absolute/path/to/connections.json npm run dev
```

```json
{"connections": [
  {"name": "dev", "config": "/home/me/.local/state/cxz/web-installation.json"},
  {"name": "k8s", "config": "k8s/web.json"}
]}
```

Automatic sign-in requires local token login. A roster hub disables it by
default. The default token file is `STATE/web-token`. The selected configuration's
`access_token_file` can point elsewhere, including a path relative to that JSON file.
On the initial browser authentication check, Vite reuses an existing gateway
session or reads this file and signs in server-side. Only the gateway's HttpOnly
session cookie reaches the browser. The access token is never included in UI
assets, browser storage or dev-server logs, and is read again for each new login
so token rotation does not require restarting Vite. Sign out still works; a page
reload signs in automatically again in this local development mode.

Automatic sign-in binds Vite to loopback HTTP and checks the browser origin
before rewriting headers for the gateway. Production builds and `npm run sandbox`
do not load this dev-only configuration. Stop the sandbox before starting dev if
it is using the same port; `npm run dev -- --port 5174` selects another.

Vite refreshes frontend code, not the running gateway. If container path hints
report `permission_denied: path outside project workspace`, the gateway still
has the older workspace-only restriction. Refresh its image after updating cxz,
or run the gateway from the updated checkout on the Manager host:

```sh
npm --prefix ts run build
cxz web down
go run ./cmd/cxz web serve --assets-dir ./internal/webui/assets
```

Keep that foreground process running while using Vite. This replaces only the
web gateway; existing projects do not need to be recreated. Running `web up`
without updating its image uses the same older gateway code.

## Connections behind a hub

A gateway that fronts other installations (`connections` in `web.json`) either
dials each one or, for an attached connection, waits for that installation's
gateway to dial in. When it cannot reach one, the hub answers itself and says why
in `Cxz-Connection-State`, because a status alone could as well be the remote's
own answer:

| State | Status | Meaning | What the browser does |
| --- | --- | --- | --- |
| `detached` | 503, `Retry-After` | An attached connection whose gateway is not dialed in | Shows that it is waiting, asks again after 2 seconds and then less often, at most 15 seconds apart, and opens the connection once it is attached. A hidden tab holds its next question until it is visible. |
| `unreachable` | 502 | The gateway was asked and did not answer | Shows that the hub could not reach it, with **Retry** |

A response that came from the remote never carries the header. Neither state
affects the other connections: **Back to sessions** leads to the ones that work,
and `/setting/connection` marks the one that does not.

A 401 about any connection is the browser's own session with the hub being gone,
after a hub restart or expiry; the hub reports a remote's refusal as 502. An open
page whose calls or subscriptions get one asks `/auth/status` once, and shows the
sign-in form if that says the same. Signing in returns to the same address.
Message and answer drafts are in the tab's session storage and are there again;
so is a paste, but an attachment that was still uploading has to be added again.
Text in other open forms and dialogs, and open terminals, are lost.

A person's node that is removed while they have it open is refused with 403. The
page then asks for the list again, and if the node is not on it says that it is
gone and offers the remaining nodes. Somebody who is suspended loses their session
instead, so they see the sign-in form, and the reason when they try it.

A connection lost while in use keeps its page and loaded rows. Calls that fail
report the same sentence in place of `HTTP 503`, and the subscriptions reconnect
by themselves. When a subscription uses a WebSocket, a browser cannot read a
refused handshake. That subscription reports a stream failure. The next project
or session List can report the gateway's refusal.

### Usage of all connections

With more than one connection, **Accounts** has a scope beside its toolbar: the
connection it shows, or **All connections** (`/account?scope=all`). The second is
one usage report over every connection, with a row for each connection and each
account. It covers what the report of one account does: the recent 30 days, a day,
and the calendar, in tokens, turns and reported cost. There is no total of time,
because `ConversationStats` reports none.

The browser adds it up. It asks each connection for its own
[statistics](conversation-stats.md) at once, over the same interval, and shows
each answer as it comes.

- A connection that is not attached, cannot be reached, refuses, has no usage
  store or is too old for the call is **unavailable**, with the reason in its
  row. It is not a zero, and the total says it is partial and who is missing. So
  is one that gives no answer in 20 seconds; the others do not wait for it.
- An installation is counted once, however many connections lead to it: a hub's
  own machine that also joined as a node, or one that is both dialed and attached.
  They share a row with all their names. What says so is the
  [installation ID](installation.md#installation-id) that each reports, so a
  connection's numbers are added only once its ID, or that it has none, is known.
- A manager from before there was an ID has none, and one can fail to answer for
  it. Such a connection counts by itself. Where that could count an installation
  twice, the report names the connections.
- An account that the [hub keeps](accounts.md#accounts-kept-at-a-hub) is one row
  over its nodes, unless its logins are pinned to different provider accounts. Any
  other is its node's own and has a row there, "Only on NAME", also when another
  has the same name. The rules are
  [the same as the command line's](conversation-stats.md#one-account-over-several-servers).
- **Nodes** says of how many connections an account's numbers are. "2 / 3" with
  "Incomplete" and a name means that the third has the account, or may, and gave
  no usage for it.
- A heading of the accounts' table sorts by its column, and once more the other
  way. An account whose number is not known is last either way.
- The hub is asked which accounts it keeps. If it does not say, an account that it
  took over from a node is listed for each node, and the report says why.
- **Refresh** asks everything again, unavailable connections included. Nothing is
  asked in the background; answers are kept for a minute, as in the other reports.

## Reaching it from another machine

Two ways, and the first needs nothing new:

- **An SSH tunnel.** `cxz connection tunnel work` forwards `127.0.0.1:7350` on
  your client to the same address on the host, so the loopback origin matches on
  both ends and SSH encrypts the hop. See
  [remote access](remote.md#browsing-through-the-tunnel).
- **HTTPS on a reachable address**, for a device that cannot tunnel, such as a
  phone on a private VPN. That needs a certificate the device trusts:

```json
{
  "listen": "192.0.2.10:7350",
  "origin": "https://cxz.example.vpn:7350",
  "tls_cert": "/absolute/path/to/certificate.pem",
  "tls_key": "/absolute/path/to/private-key.pem",
  "access_token_file": "web-token"
}
```

`cxz web up` creates the token only together with the default `web.json`. When you
write the file yourself, name one with `access_token_file`, which has no default,
and create it: 32–4096 characters on one line, here beside the file.

```sh
(umask 077; openssl rand -hex 32 > web-token)
```

Use a certificate for that exact hostname. `0.0.0.0:7350` listens on every
interface and requires firewall rules restricting access to the VPN. cxz does
not issue certificates or install them into any trust store.

- **Behind a TLS-terminating proxy**, such as a Kubernetes Ingress. Set
  `"tls_proxy": true` (or `--tls-proxy`) with an `https` origin and no
  certificate: the gateway serves plain HTTP to the proxy, and sends HSTS and
  its `Secure` cookie as if it terminated TLS. The proxy must keep the browser's
  `Host` header, and the gateway's listen address must be reachable only by
  the proxy. See [Kubernetes](kubernetes.md).

### Attaching to a hub through a forward proxy

A gateway nothing can reach attaches to a hub by dialing out (`hub` in the web
settings, or `--hub`). It honours `HTTPS_PROXY` and `NO_PROXY`, upper or lower
case, from the gateway process's environment, and `cxz web join` from its own.
`HTTP_PROXY` applies only to an `http` hub origin. The proxy is an `http://` or `https://` URL, optionally with
`user:password@`, and must allow `CONNECT` to the hub. SOCKS proxies are
refused rather than bypassed. As with other Go programs, a loopback hub is
always dialed directly. The hub's `ca_file` does not apply to an `https://`
proxy, which is verified with the system roots.

`cxz web serve` reads the shell's environment. `cxz web up` does not copy it
into the container it creates. On Kubernetes, set the variables on the `web`
container; `deploy/kubernetes/components/attach` shows the patch.

## What `web up` creates

`<manager-container>-web`, using the installed Manager's image, with Docker's
`unless-stopped` restart policy. It survives terminal closure and host reboot,
and serves the packaged UI, browser authentication and an HTTP proxy to
the Manager's Connect API. The Manager's `run` directory, web token and
configured certificate and key are read-only. The container has no Docker
socket or Manager database mount. It can write the audit directory and, for
a [hub](#several-people-on-one-gateway), its own `state_dir`. The OIDC client
secret, roster service key and optional CA files are read-only. Configured files
must exist at the same absolute paths on the command host and Docker engine host.
Share those files explicitly when using a remote engine.

```sh
cxz web status           # container, origin, token, image skew, hub attachment
cxz web down             # remove the container; configuration and token stay
```

`status` answers "is it up, what does it serve, and is it current" without
`docker inspect`. It reports the gateway's image against the Manager's: after a
version switch that could not refresh it, the gateway serves the previous
version's UI against this version's Manager, which is the one skew a browser
cannot show you.

What is saved is not served until `cxz web up` applies it. While `web.json`
differs from what was applied last, `status` marks the address as `saved, applies
after cxz web up`, says what is being served, and names other settings that wait
the same way. JSON output has the latter as `applied` and `pending`; `origin` and
`published` are the saved ones.

Its `hub` line says how a gateway that [dials a hub](#attaching-your-own-machine-to-a-hub)
stands with it: `attached` or `retrying`, since when, and the last error while it
retries. `not configured` is a gateway without a hub, and `unknown` one started
before it kept this; `cxz web up` replaces it. JSON output has the same under
`hub`. The gateway keeps this in memory of its own (a 64 KiB tmpfs), and its log
has a line each time it is attached or detached.

## Configuration and lifecycle

`web up`, `web serve` and `web status` read the same configuration:

```sh
cxz web up --config /path/to/web.json --listen 192.0.2.10:7350
cxz web serve --config /path/to/web.json
```

- Default file: `STATE/web.json`, where `STATE` follows `--state`, `CXZ_STATE`,
  `$XDG_STATE_HOME/cxz`, then `~/.local/state/cxz`.
- `--config` selects a different JSON file. Unknown keys are rejected.
- Explicit `--listen`, `--origin`, `--tls-cert`, `--tls-key`, `--tls-proxy` and
  `--access-token-file` override file values.
- Relative file paths in JSON resolve against the JSON file's directory;
  relative command-line paths resolve against the current directory. Use absolute
  paths rather than `~` inside JSON.
- Successful installation saves the resolved settings in
  `STATE/web-installation.json`. These contain file paths, never token/key values.
  If no default `web.json` exists, subsequent commands reuse this saved configuration.
- `web up` generates `STATE/web.json` and `STATE/web-token` only when neither
  default file exists, and never overwrites either one: a token already pasted
  into a browser keeps working. A `--config` path that does not exist is an
  error, not a cue to generate one.
- Re-run `cxz web up` after changing configuration, renewing certificate files
  or rotating the token. It replaces/starts the web container. An invalid local
  certificate or token is rejected before stopping the old gateway.

### Changing the host from a browser

A browser reads the installation's host settings under
[**Settings → Installation**](web-settings.md#host-settings), and changes them
only where the gateway's configuration says so:

```json
{
  "listen": "127.0.0.1:7350",
  "origin": "http://127.0.0.1:7350",
  "access_token_file": "web-token",
  "host_changes": true
}
```

- `host_changes` is off by default, read from the file only, and applied by the
  next `cxz web up`. Read [what it hands out](security.md#changing-the-host-from-a-browser)
  first.
- An installed gateway has neither the host's files nor its Docker. The host
  answers it, over the private socket of the
  [installation file editor](web-settings.md#installation-files), while
  `cxz web config-editor` runs there. `cxz web serve` needs no such helper.
- The owner of the installation may: whoever signs in to a gateway of one owner,
  at a [hub](#several-people-on-one-gateway) an administrator for the hub's own
  installation, and for an attached node the person it belongs to. Each
  installation goes by its own `host_changes`, whatever the hub in front of it
  has.
- Every change, refused ones too, is recorded: when, by whom, from which address,
  what and with which answer. `cxz web audit` shows the record on the host, and
  the settings page its last 50. At a hub the hub records it as well, with the
  person's ID. The hub refuses host changes made with a roster app key or a
  CLI sign-in. It records the holder and, for an app key, the key ID. A
  credential that cannot be verified identifies nobody for the record.

  The record is in `STATE/web-audit`, private to the host's user, and stays when
  the gateway is replaced or removed. `changes.jsonl` and `refusals.jsonl` hold a
  JSON object for each, and each keeps up to 1 MiB and as much of what was before
  in a file ending in `.1`; refused attempts push out no change. The same is a
  line of the gateway's log, `docker logs <manager-container>-web`, which goes
  with its container. A gateway from before this has only that, also after the
  Manager updated itself, until the next `cxz web up` or `cxz install
  --recreate`; `cxz web status` says so.
- Kubernetes has no host to change; the setting does nothing there.

### Several people on one gateway

A gateway with no `identity` block has one owner who signs in with the local
web token. To attach several machines for that owner, keep the same gateway
configuration and add this member to `web.json`.

```json
{ "identity": { "state_dir": "owner-hub", "token_login": true } }
```

For several people, [set up a roster hub](roster.md). One hub serves one
tenant. Configure both `identity.oidc` and `identity.roster` in the file.
Register the browser client with Hydra and give the cxz app its permissions
in roster. Use a fresh, dedicated `state_dir` for the hub's database and
skill uploads. Keep it when replacing the web container. An incompatible
database is refused. On Kubernetes use the [hub overlay](kubernetes.md#several-people-on-one-gateway).

**Sign in with SSO** takes the browser to the roster Login App through Hydra
and back to the original page. The ID token identifies the holder by `sub`.
The profile menu shows their name and, when verified, email. The holder needs
`/cxz.Hub/Use` in the tenant-wide [app grants](roster.md#bind-a-role).
A member opens only their own machines. The first visit offers to add one.
An administrator can also use the hub installation and its configured connections.

Local owner login defaults **off** with roster. If the operator explicitly sets
`token_login` to true, **Use the administrator token** signs in the local owner
independently of roster. This also enables administrative update commands on
the hub host. The owner has no roster API keys. A private, separate
`access_token_file` is required even with this sign-in disabled. To create it
alongside a new configuration, use a fresh filename.

```sh
(umask 077 && set -C && openssl rand -hex 32 > web-token)
```

The hub watches roster for changes and rechecks access periodically. Losing
access ends sessions and disconnects nodes while preserving their records.
See [suspension and revocation](security.md#several-people-on-one-web-gateway).
Signing out of cxz ends the hub session. The issuer can still have its own
browser session.

### Attaching your own machine to a hub

Each person attaches the gateways of their own machines. A roster member
needs `/cxz.Hub/Nodes` to manage them. The machine dials the hub, so it
needs no address the hub can reach. The hub issues the join token and the
machine credential. Keep both separate from any roster key.

1. Sign in to the hub and choose **Add node**, under **Settings → Connections**
   or on the page shown while you have none. A name is 1–40 lowercase letters,
   digits or hyphens, and not one of yours or of the hub's connections already.

2. On the machine, which has a Manager installed, run the two commands the hub
   shows:

   ```sh
   cxz web join https://cxz.example:7350
   cxz web up
   ```

   Paste the join token at the prompt to keep it out of shell history.
   The page also offers a command with `--token`. The token is shown once,
   works once, and expires after 15 minutes.

   `join` saves the credential in `STATE/web-hub-token` and sets `hub` in the web
   configuration, which it creates if there is none. A hub whose certificate
   comes from a private CA needs `--hub-ca-file CA.pem` before its address, with
   that CA's certificate on this machine; without it `join` says the CA is not
   trusted, and the token is not used up. `join` reaches the hub as the attachment
   does, [through a forward proxy](#attaching-to-a-hub-through-a-forward-proxy)
   if its shell has `HTTPS_PROXY`. `cxz web up` does not pass that on to the
   gateway it creates, so a machine that can join may still not attach.

3. The hub's page says when the node is attached, and **Open** goes to it. It is
   one of your connections from then on, also at
   `https://cxz.example:7350/session?conn=%40box` for a node named `box`.

For a [Kubernetes worker](kubernetes.md#worker-connected-to-a-hub), run
`cxz web join --print` on any machine that can reach the hub. Store the
returned credential and hub origin in the worker's `cxz-hub` Secret.

**Settings → Connections** lists your nodes, whether each is attached, and when
it last was. The menu of a node has:

- **Rename**. The node stays attached. Addresses with its old name stop working;
  those with its id do not.
- **New join token**, to rotate the credential or replace a lost one, with the
  same two commands. The old credential stops working, and its connection ends,
  when the new token is used.
- **Remove**. The node's connection and open streams end at once and it cannot
  come back. The machine's gateway keeps trying until `hub` is taken out of its
  configuration. The skills that the hub brought stay there, as the machine's own.
  The hub's log says which user removed which node, by their ids.

A node that logs `this node is suspended` belongs to somebody the hub no longer
admits. It keeps trying, and needs nothing done once they are admitted again.

An administrator with node management access also sees everybody's nodes,
owners and suspensions. They can remove another person's node. Opening,
renaming and rotating its credential remain with the owner.

Attaching hands the hub this machine's installation. Read
[what that means](security.md#several-people-on-one-web-gateway) first.

`cxz self-update` on the Manager host refreshes a running installed web container
after the Manager, using the same image. `cxz use VERSION`, `cxz use @edge` and
`cxz use @stable` also refresh it as part of the host version switch. Missing or
stopped web containers are not started by updates. `--client-only` and Windows
frontend updates do not update a remote gateway. A foreground `cxz web serve`
process is not managed by these commands; background automatic Manager rollout is also
separate from this host-command integration.

A target image must support this gateway; take it down with `cxz web down`
before selecting a release that predates the command it starts. Installation checks this before replacing
the gateway. If startup fails, the previous container is restored when possible,
and the update reports failure rather than claiming the web update succeeded.
Manager/agent versions are not rolled back by a web failure. A version switch
that fails here remains retryable using the same `cxz use` command.

```sh
cxz web down             # removes only web; configuration/token/certificates remain
cxz web up               # creates it again from configuration
cxz uninstall            # removes web and Manager; retains projects and data
```

Use `docker logs <manager-container>-web` for startup diagnostics and
`docker stop <manager-container>-web` to temporarily stop it; `cxz web status`
reports either state. A gateway restart invalidates browser logins; sign in
again. It does not stop agent turns. `cxz web serve` runs the same gateway in
this terminal for developing cxz itself, and Ctrl+C stops only that gateway.

### Accounts on every node

**Your accounts**, below the nodes in **Settings → Connections**, are kept at the
hub, and each is the same account on all of your nodes, with the same alias and
name. Logins are not kept: log in on each node, in its own **Accounts**.

- **Add account** makes one for Claude or Codex. The agent is fixed from then on.
  For Claude, choose whether it logs in once on each node or for each session.
  **Edit** changes the alias, display name and description everywhere.
- **Nodes** says how each node stands with it: `logged in`, `needs a login there`,
  `each session logs in` for a Claude account set to that, `not used there`, `once it attaches`, or
  `did not take it` with the reason. The hub checks again about once a minute.
- Click a node to say **Do not use it on this node**. The account is retired
  there: its sessions stay, and nothing new can use it. The hub remembers that for
  a node that is away.
- **changed there** is an account that was edited on the node. The hub did not
  replace it: keep the node's, or use the hub's version.
- **its alias is taken there** is another account of the node's own with that
  alias. Rename either, or do not use this one there.
- **Remove** retires it on all nodes, and **Restore** undoes that. No session or
  login is deleted.
- **Unpin provider account** lets the next login, on any node, be another provider
  account.
- **Accounts on one node only** lists what the hub does not have. **Keep at the
  hub** gives your other nodes the same account, and changes nothing where it is.

Nobody else sees them, administrators included. A gateway without an `identity`
block has no such section.

### Skills on every node

**Your skills**, below the nodes in **Settings → Connections**, are kept at the
hub and brought to each of your nodes; one that is not attached gets them when it
attaches. [What a skill is](skills.md) does not change.

- **Add skill** takes the skill's folder, or its files if it has no
  subdirectories. One of the same name is replaced whole. A browser does not say
  whether a file is executable, so a file that begins with `#!` is made so. `.git`
  and what desktops leave in folders is left out. It also takes
  [a zip or tar.gz](skills.md#from-an-archive) of at most 32 MiB, whose digest and
  files it shows first. The hub fetches nothing from a URL.
- **Download** in a row's menu gives the skill as a zip.
- **On by default** is the skill's default on every node. A new one is off.
- **Nodes** says where it is: `synced`, `on its way`, `once it attaches`,
  or `did not take it` with the reason the node gave.
- **changed there** is a node whose version did not come from the hub. It is not
  replaced. Click it to keep the node's version, after which the hub leaves that
  skill there alone, or to use the hub's.
- **Remove** deletes it from the hub and from your nodes, except where it was
  changed.
- **Skills on one node only** lists what the hub does not have. **Keep at the hub**
  copies one there, and so to your other nodes.

Nobody else sees them, administrators included. A gateway without an `identity`
block has no such section.

### Updating nodes

**Updates of nodes**, below the nodes in **Settings → Connections**, says which version
each node runs, who updates it, whether a newer one is available, and what came of the
last update. An administrator sees everybody's nodes there, which gives no other access
to them.

A roster member needs `/cxz.Hub/Updates`. A node can be updated from here
once [its host agreed](updates.md#updates-started-from-a-hub). The hub
checks the requester's permission again at delivery.
**Update** in its menu starts one; **Update all of mine**, and **Update everyone's** for an
administrator, take one node after another and stop at the first that fails. A node waits
for its running turns and says for how many. One that is not attached is asked when it is
back within a day. **Cancel the update** works until the node begins.

Every request, refusal and result is in the [record](#changing-the-host-from-a-browser)
of the hub and of the node: who, which node, from which version and to which.

Only a browser session can start or cancel updates through these routes.
An app key or device access token can read status with the update grant.

| Route | Answer |
| --- | --- |
| `GET /hub/updates` | the caller's nodes; `?all=true` everybody's, for an administrator |
| `POST /hub/updates` `{"node", "to"}` or `{"all": true, "everybody", "to"}` | 201 with the requests and the nodes left out; a refusal is `{"code", "reason"}` |
| `DELETE /hub/updates/ID`, `DELETE /hub/updates/sequence/ID` | 202 |

One person may start 20 a minute, and a node takes 10 in ten minutes.

### Using your nodes from the command line

With [CLI sign-in](roster.md#register-the-clients) set up on a roster hub, run
the following from a terminal.

```sh
cxz auth login https://cxz.example:7350
cxz hub nodes
cxz --endpoint hub://cxz.example:7350/box chat SESSION
cxz auth logout https://cxz.example:7350
```

The CLI asks the hub where to sign in at `GET /.well-known/roster-terminal`, which
is answered to anybody and is 404 on a hub without CLI sign-in. It signs in
at the issuer, and only the access token goes to the hub. `GET /auth/status` with
that token, or with a key that allows `/cxz.Hub/Use`, says whose it is. A hub that
refuses a credential says why in the `Cxz-Refusal` response header.

#### A key for a script

1. Sign in as the roster holder. Under **Settings → Connections → Access
   tokens**, select **New token**. Give it a name and choose **All my nodes**
   or one node. For a single node, its scope is `node:<UUID>` and survives
   a rename.
2. Enter the [allowed methods](roster.md#bind-a-role), one per line. For a
   script that only lists nodes, keep just `/cxz.Hub/Nodes`. The suggested
   list also allows reading update status, discovering connections and
   calling project and session RPCs. Narrow it before approving. The expiry defaults to 90 days
   in this form. A blank field requests a key without an expiry.
3. Select **Request approval**. Leave the dialog open, follow the link to
   your roster account and verify the code, methods and scope. Approve with
   the same account. Copy the returned `rt_` key once and store it privately.
4. Give the CLI the key on stdin.

```sh
cxz auth login --with-token https://cxz.example:7350 < /run/secrets/cxz-key
cxz hub nodes https://cxz.example:7350
```

**Revoke** ends the key at roster. Signing out everywhere at roster does not: it
ends sign-ins, and this is a key for a script. `cxz auth logout` forgets a key
locally and leaves it valid elsewhere. See [CLI storage and restrictions](cli.md#a-hub)
and [credential security](security.md#several-people-on-one-web-gateway).

The following HTTP calls require the holder's hub browser session. Send
approval requests as JSON, from the hub's origin.

| Route | Purpose |
| --- | --- |
| `GET /hub/tokens` | List this holder's app keys without their secret values. |
| `POST /hub/tokens/begin` | Request a name, `allow` list and optional `scope` and RFC 3339 `date_expired`. Returns an approval URL, code, poll handle, expiry and interval. |
| `POST /hub/tokens/poll` | Send `{"handle":"…"}` at the requested interval. Approval returns the key once. |
| `DELETE /hub/tokens/ID` | Revoke one of this holder's keys and cancel its in-flight calls on this hub. |

## Managing skills

**Settings → Skills** is the [skill library](skills.md) of the selected
connection's Manager.

- **Add skill** takes the skill's folder, or its files if it has no
  subdirectories, by the same rules as [at a hub](#skills-on-every-node): a file
  that begins with `#!` is made executable, and `.git` and what desktops leave in
  folders is left out. One of the same name is replaced whole, after a notice.
- It also takes [a zip or tar.gz](skills.md#from-an-archive), or the `https` URL of
  one, which the Manager fetches after **Read**. A file may have 32 MiB, and what a URL
  has 64 MiB. It shows the archive's digest and
  files, those that are executable marked. If there are several skills in it, choose
  one. Nothing is stored before **Add skill**, and then only what was shown.
- **Download** in a row's menu gives the skill as a zip. **Look for an update** is
  there for one that came from a URL. It reads that URL again at once and says
  whether the archive is still the same; if not, it shows the new digest and files,
  and replaces nothing before **Replace**. If the URL needed something after `?`,
  type that again and press **Read**.
- **Default** is what projects see that have not decided for themselves. A new
  skill is off.
- **Edit files** in a row's menu opens its `SKILL.md` and other files in the
  editor used elsewhere in Settings, where files can also be added, deleted and
  made executable. **Save** replaces the contents as a whole. When the skill was
  changed since it was opened, saving is refused and the draft stays.
- **In a project** sets a skill on or off for one project, or back to the default.
- **Remove** deletes the files and every decision about the skill.
- **From the repository** is whether Claude is given
  [what a project's repository has](skills.md#what-the-repository-has), by default
  and in one project. While that project runs, it lists what there is, and why any
  of it is left out: one that is **Shadowed** has the name of a skill or file of
  yours.

Changes reach a session at its next agent start; none restarts an agent. The list
follows changes made elsewhere, such as with `cxz skill`, within a few seconds. A
session's own decision is not shown, and is made with
`cxz skill enable --session`.

On a node opened through its hub, a skill the hub keeps is marked **kept at the
hub**. Its default and contents are changed there, since the hub would undo a
change made here; its files can be read, and projects still decide for
themselves. A node's own gateway marks a skill that a hub brought, but does not know
whether the hub still keeps it and offers to change all of them.

**left out for Claude** before a description names front matter of that skill
[which Claude is not given](skills.md#what-claude-is-given-of-one).

## Managing MCP servers

**Settings → MCP servers** has the [registrations](mcp.md) of the selected
connection's Manager and what its sessions run of them.

- **Add server** registers a command that speaks MCP over stdio, or an HTTP URL. A
  command runs in the container of every project that has the server on, with that
  project's files and network access. A new server is off by default.
- **Edit** in a row's menu replaces the definition. Values of the environment and of
  headers are never sent to a browser: the form has their names, an empty value
  keeps what is stored, and a removed row deletes it. A Manager that does not
  know this yet gets no **Edit**, since saving there would drop the values.
- **Default** is what projects have that have not decided for themselves, and
  **In a project** decides for one of them or returns it to the default. Servers
  cxz provides, such as `cxz_tasks`, can only be switched.
- **In its sessions** lists what each running agent of that project started with and
  the state of each connection. When the saved settings differ, it says what the
  next agent start adds or drops. A menu there has the server's **log** (stderr, with
  values of its environment masked) and **Reconnect**, which closes the connection so
  that the next request opens another. An agent holds its HTTP connections itself,
  so those have neither.

Saving never restarts an agent. The page reads again after each change made on it
and with **Refresh**; it does not follow changes made elsewhere.

## Choosing a model

**Add session** has a model picker under the account. **Provider default** sends
no model, which leaves the choice to the agent; the other rows are what
`AccountService.Models` reports for that account. Reading them runs the same
helper as Auxiliary AI. Where the helper has no login for the account, the rows are
what the agent offers without one, and the dialog says so: this account may be
allowed others or fewer. The session can be created either way.

The picker starts from the first of these that there is:

1. **This browser's own default**, kept as `session.defaultModel.claude` or
   `session.defaultModel.codex` in the browser's settings.json. Tick **Default for
   this agent in this browser** to keep a choice. An empty value is the provider's
   default, chosen over the installation's. Choosing what the installation starts
   with anyway removes the key.
2. **The installation's default**, set in
   [Settings → Installation → New sessions](web-settings.md#installation) and the
   same for everyone who uses that connection.
3. The provider's default.

Neither changes an existing session. The dialog waits for the installation's
answer before a session can be created without a choice; when that fails it says
so and starts from the provider's default.

The CLI also starts from the installation's default, after its own:
`--model`, then `claude_model` or `codex_model` in the `settings.jsonc` of the
machine that runs `cxz`. No RPC reads or writes that file, so a browser neither
sees nor changes it. See [settings](settings.md#model-defaults).

In a conversation, the composer's Model menu changes that session only. It heads
the list with the time the shown catalog was recorded, says when the provider
does not confirm the applied value (Codex does not), and **Refresh choices** asks
the agent again. That needs an idle session. The menu closes when the new catalog
arrives; a refusal or an agent that does not answer within 20 seconds is
reported beside the row, and the earlier choices stay.

## A project's devcontainer configuration

The project page's **Devcontainer configuration** shows the file the project was
given, or **Found automatically** when the manager looks for one by itself, and
has two actions. They need a Docker installation. On Kubernetes the field is
**Kubernetes settings**: it shows the project's CPU and memory beside the
installation's, what its next pod gets and what its pod has now, and
**Change CPU and memory** saves others. The running pod
[gets them without a restart](kubernetes.md#changing-a-projects-cpu-and-memory)
where Kubernetes can do that. Otherwise the field says why not and offers what
helps: **Apply to the running pod**, **Replace when idle**, which **Do not replace**
takes back, or **Replace now**, which asks first because it interrupts what runs.

**Effective configuration** is the web's `cxz devcontainer render`: what cxz
handed the devcontainer CLI, each Compose file in merge order and the merged
result, read-only. It is what was written when the container was last built, so
a project that has never been started has none. Files that lead
[out of the workspace](security.md#files-a-project-names) are left out, and the
view names them. When the container's Compose
file came from the installation's [default template](docker.md#the-default-devcontainer),
the view says so. A template without Compose leaves no such trace; then the view
only says that no single file of the project's own was found.

**Change configuration** picks another file. A container keeps the
configuration it was made with, so the change is a Remove followed by a Start
with the new file. The dialog says what that costs: sessions stop and whatever
was written only inside the container is gone; the workspace, sessions, history
and volumes stay. A configuration that asks for access beyond its container
stops at the usual trust question, marked with the kinds of access as when a
project is started. The manager is asked before anything is removed: a file
outside the workspace, one it cannot read, and a question that is answered with
Cancel leave the container running with the file it had. After a yes it also
gets a missing image first, since what the image adds is asked about too. What
goes wrong later, such as a failed build, leaves the project without a container.
A manager older than this check says all of it only once the container is gone.

The shared Compose override and the default template are for every project and
decide over the host, so the web shows them but changes them only where the host
allows it, as [devcontainer defaults](web-settings.md#devcontainer-defaults).

While the project is running, the dialog lists the devcontainer files it finds
in the workspace folder of the container. Otherwise, or when that folder is not
the workspace's root, type the path relative to the workspace. A chosen file
cannot be cleared again: the manager reads an empty choice as "keep the current
one". The files themselves are edited in the workspace.

[Settings → Installation](web-settings.md#project-containers) says which projects
use the default template and which need to be recreated.

A Kubernetes project has [settings](kubernetes.md#devcontainer-settings) instead
of a file. They are set when the project is added and no RPC changes or returns
them, so the page offers neither action.

## Current support

| Area | Web support |
| --- | --- |
| Projects and sessions | Shared inventories and watches, creating/opening sessions, client-side visibility filters, editable titles and aliases |
| Project configuration | [Effective configuration](#a-projects-devcontainer-configuration) and changing the devcontainer file with a confirmed container recreation, on Docker |
| Accounts | Profile registration, an account's one login, a login for each session of a Claude account set to that, and helper login |
| Search | Indexed server search, project/date filters in an attached panel below the search bar, match filters, result paging and event navigation |
| Shared memory | Project library, revision-checked documents, snapshots, forks, merge, import, rename and trash controls |
| Conversation | Virtualized paged history, live events, Markdown, highlighted code, model/effort snapshots, response metrics and copy |
| Drafts | Composer drafts, pending Question answers/step and paste chips survive navigation and reload in tab-local sessionStorage |
| Sending | Explicit Send or Ctrl+Enter; mutation IDs; no automatic replay after ambiguous failure |
| Session control | Interrupt, stop/resume, restart, fork with inherited account/settings/history, permanent erasure with confirmation; queued-message cancel/recall |
| Approval | What is being asked beside allow/deny, full tool input/output/approval inspection, and the session's [permission mode](approvals.md#permission-modes) with confirmation for full control |
| Questions | Claude choices/free text/previews; Codex requestUserInput and asynchronous questions; recorded replies |
| MCP requests | Basic request display; schema-based elicitation forms still require the TUI: answer in `cxz chat SESSION` |
| Model and usage | [Starting model](#choosing-a-model) for a new session, with a default for the installation and one for the browser, model/effort selectors with catalog time and refresh, account quota/reset, context gauge, per-response metrics and retained conversation statistics, also [over all connections](#usage-of-all-connections) |
| Work status | Active sessions, pending requests, provider background-task reports |
| Files and input assistance | File/folder upload, large paste attachments, path completion, /download, project session mentions and secret file chips |
| Workspace editor | Wide-view Monaco file preview; explicit Connect embeds OpenVSCode in the project devcontainer |
| Workspace shell | Ctrl+Backquote or toolbar toggle; retained terminal tabs, drag docking, resize, WebGL with fallback |
| MCP servers | [Registrations](#managing-mcp-servers) with write-only secrets, defaults, per-project activation; connection state, logs and reconnect of each session |
| Skills | The Manager's [skill library](#managing-skills): add, edit files, default, per-project activation and removal |
| Settings | Browser-local JSON document, language/theme, editor fonts/indentation/palette, terminal behavior, voice input and sounds |
| Installation | [Version, channel and pin](web-settings.md#installation) (read-only, with the host commands); shared Docker engine status, start, stop and build-cache cleanup; [host settings](web-settings.md#host-settings) where the host allows it |
| Attention | Unread session markers, favicon badges and completion/question sounds after browser interaction |
| Voice | Browser speech recognition, configured language or browser preference, optional local-only recognition |
| Auxiliary AI | Live response summaries, helper profile configuration, automatic preferences, run/cancel, suggestions/title results and task usage |
| Authentication | Token login, Secure/HttpOnly/SameSite cookie, sign-out and expiry; on a multi-user hub, [roster sign-in and app grants](#several-people-on-one-gateway) |

There is no UI yet for MCP schema elicitation forms, the overall history budget
(`cxz manager records`),
changing the installed version, logs/debug
recording, multiple composer cursors or line move/duplicate shortcuts.
[Web/TUI parity](web-parity.md) tracks these remaining interfaces. The Manager's
RPC availability is independent of which UI controls exist.

A disconnected mutation may have reached the Manager even if the browser did
not receive its result. The draft remains; check the conversation before
explicitly retrying. Switching tabs or suspending the phone does not cancel an
agent's turn. A retention gap means the missing journal entries cannot be
recovered from the browser.

## Architecture and authentication

The Manager exposes its **actual registered gRPC server** through payday on a
private HTTP Unix socket, `STATE/run/web.sock`, with owner-only permissions. All
registered services, their generated method definitions and the existing Manager
interceptors are used by Connect/gRPC-Web. Adding a Manager RPC does not require
a corresponding web implementation or forwarding method. Native gRPC continues
on `STATE/run/daemon.sock`; project-container runtimes do not open the web socket.

The `cxz web` frontend server forwards authenticated RPC requests as HTTP to that
socket, without decoding messages or maintaining a second service registry. A
host-side `web serve` reaches an installed Manager through `docker exec` and
`_web-bridge`; the installed web container uses its existing read-only run mount.
No additional network port is opened on the Manager. Browser cookies remain in
the frontend server; request cancellation, streaming responses, RPC errors and
metadata pass through to the Manager.

The frontend still owns UI files, browser authentication and the HTTP/WebSocket
bridges for terminals, uploads and OpenVSCode. `POST /editor/connect` prepares the
workbench bridge and keeps its connection token server-side. Ordinary resource
RPCs, including `Session.Patch`, `Session.Erase` and `Session.AuxEvents`, go
directly to the registered Manager handlers. The browser uses generated
protobuf-es descriptors, Connect transport and payday Store/Queries; journal
Events is a separate ordered stream from resource Watch.

Both the Manager and web frontend need this architecture change. Updating only
the UI or frontend against an older Manager produces a `502` explaining that
the Manager Connect endpoint is unavailable; a Manager that is stopped is
reported as not reachable instead. Update/restart the Manager first,
then refresh the web frontend. Projects do not need recreation for this listener
change. A foreground `web serve` is refreshed by restarting that process.

There is no REST conversation API. `/auth/login`, `/auth/status` and
`/auth/logout` are browser-session endpoints, and `/auth/methods` says how to
sign in. Without an `identity` block a gateway has one installation-owner
capability, not multi-user accounts or per-project ACLs.
The browser token therefore authorizes conversation reads and available actions
across the connected Manager's projects. Do not distribute it to untrusted users.
It cannot change the Docker engine's settings or the default devcontainer, which
[are the host's](security.md#what-a-browser-or-an-access-token-cannot-set).
Nor can it trust a project's configuration that asks for the host: the start is
refused with what is asked, and somebody trusts it in the browser, where starting
the project shows [the same list](security.md#what-the-trust-check-sees), or with
`cxz up` on the node's host.

With an [`identity`](#several-people-on-one-gateway) a session belongs to a user:

- An administrator can access the hub's installation and configured
  connections. Each RPC still requires the corresponding app grant.
- Anybody else is refused both, on every route and not only in the list. They
  reach the UI's files, their own session and their own nodes. There are still
  no per-project ACLs.
- A node is its owner's only. An administrator can list and remove it, not open
  or rename it.
- A connection requires a browser session or a [program credential](#using-your-nodes-from-the-command-line).
  Bearer credentials go in `Authorization`, never a URL. The hub checks the
  caller's app grants on RPCs and their WebSocket subscriptions.
- Losing roster admission ends the holder's sessions and suspends their
  nodes. The hub retains their data.
- An attached gateway trusts its hub completely. It checks no user, so the hub's
  routing is the only barrier between people whose gateways attach to one hub.
  It checks no `Origin` either: the hub compares the browser's with its own, and
  refuses a WebSocket for a connection that sends none.
- The hub limits failed local web-token sign-ins and invalid program
  credentials separately. Ten failures in a minute from one address block
  that path until the minute ends. Clients behind the same proxy share a
  limit. OIDC sign-in remains available.

The token stays out of URLs and localStorage. Login creates a random, expiring
server-side session. Logout/expiry cancels that session's active gateway
requests; agent turns remain independent. Origin and Host must match the
configured HTTPS origin, including for mutation requests. Cross-origin access
is disabled. Markdown is sanitized, embedded HTML cannot execute scripts, and
external images are disabled. Assets are served from the files packaged in the web container; they are not
embedded in Go binaries. Source deployments can select a built assets directory.

The broader feature contracts and support matrix are tracked separately in
PR #78; this page describes the current implementation in this checkout.

## UI development without a server

Use the [WASM design sandbox](web-sandbox.md) to preview the same UI with
simulated sessions, approvals and tool progress. It is a separate development
entry point and is not included in the installed web gateway.
