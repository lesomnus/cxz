# Security and boundaries

What cxz does and does not protect you from. Read this before pointing it at
something sensitive.

## What cxz is not

**Not a sandbox for the agent.** The agent runs in a devcontainer cxz owns, with
your workspace mounted writable. That is isolation from your host, not isolation
from your code. Claude runs with its default tool set; Codex runs with its
`untrusted` approval policy and no nested sandbox.

**Not protection from hostile configuration.** `--trust-config` and the inline
**Trust** choice mean you have read the devcontainer configuration. An
`initializeCommand` runs on your host with your privileges. cxz says
[what it saw](#what-the-trust-check-sees) of what a configuration asks of the
host, and that is not everything.

**Not exactly-once.** A crash can leave a tool call in `delivery_unknown`. Check the
history before repeating a task.

## Credential boundaries

- Each session has its own agent configuration, HOME, cache and temporary
  directory. Refresh tokens are **never** copied between sessions or projects.
- Host credentials are never imported implicitly. A session without a login fails
  rather than falling back to environment API keys.
- No manager socket and no credential directory is mounted inside a project
  container. An agent cannot reach your other projects or accounts.
- No host port is published. The path is client → the manager's private socket over
  Docker exec stdio → the project network with a capability → a scoped runtime → the
  supervisor.
- Project TCP is authenticated, not encrypted. The Docker operator is trusted.
- A capability is a secret proving access to a specific project or account. Public
  IDs and aliases are not capabilities.

- The token of a Claude account that logs in once is given to the Claude process of
  its sessions, and is **good for a year**. The agent can read it, as can anything that
  runs as its user in the project's container, and it is not limited to the session,
  the project or cxz. Whoever has it can use the subscription until it expires.
  Give an account that you use with repositories you do not trust
  [a login for each session](accounts.md#claude-a-login-for-each-session). See
  [where the token is and what does not get it](accounts.md#claude-one-token-for-the-account).

### Moving a session

A [move or an export](projects.md#moving-a-session-to-another-installation) carries
the conversation and never a login or trust in a project's configuration. Provider
files are chosen by a list of what is wanted, and opened so that a link the agent
puts in their place cannot lead to its credentials.

What arrives is untrusted, whoever sends it. The destination makes its own session
id; refuses an archive that is damaged, of a newer version or over the limits, a file
that is not one a conversation has, and a conversation id, model or effort that would
reach the provider's command line as an option. It does not judge what was said: a
conversation can hold instructions, and its permission mode comes with it. Import
only what you would let your agent read.

A CLI sign-in or roster app key can export, import, move or erase sessions
only on permitted nodes and with the corresponding method grants. The hub
refuses agent login and trust decisions through program credentials.
Account logout can still remove a saved login if granted. A hub that forwards
a move can read the conversation and stores none of it.

### What a browser or an access token cannot set

Some settings decide what runs with the privileges of the installation's host.
The shared Docker engine is a privileged container, so whoever chooses its image
or its mounts is root there, and the default devcontainer sets the mounts and
privileges of every project that has none of its own. A web gateway refuses to
pass these on, from a browser's session and from an access token alike:

| Call | Through a gateway |
|---|---|
| `InstallationService/SaveEngine` | refused |
| `InstallationService/StartEngine` | only without a spec, which starts the engine as its host has saved it |
| `InstallationService/SaveDevcontainer` | refused |
| `/configuration/compose`, `/configuration/template`: the same settings as files | a browser's session reads them; changing them is refused here, and an access token gets neither |
| `InstallationService/SaveSharedFiles` | refused |
| `ProjectService/Start` and `Check` with `trust_config` | from a browser's session; refused for an access token |

A hub refuses them as well as the node's own gateway, so a node with an older cxz
is covered once its hub is updated. The answer says what to run on the host:
`cxz edit`, then `cxz docker up`; `cxz edit docker-compose`; `cxz config files`. The Manager itself still takes them from `cxz`
on its host, and over `ssh://`, `mtls://` and `tcp://`, whose clients are the
installation's owner.

Where the host allows [changes from a browser](#changing-the-host-from-a-browser),
its owner edits the [engine settings](web-settings.md#engine-settings) and the
[devcontainer defaults](web-settings.md#devcontainer-defaults). Those go to the helper on
the host, not through these calls, which stay refused, and never for a token.

This is no sandbox either. A session or a token can still tell an agent what to
do, and an agent can write its project's devcontainer. Starting that is what the
next section is about: a person at a browser is shown what it asks of the host and
may trust it, and a program with a token cannot. A token still starts a project
whose configuration is trusted already, or asks for nothing.

Who may trust in a browser is who reaches the node there: its owner, and nobody
else on a hub, administrators included.

### What the trust check sees

Before a project's own configuration is used, cxz reads it and stops if it asks
for more than its container. It names each place and what is asked, with the path
or the capability, and never a command or an environment value:

| Asked for | Where |
|---|---|
| a path outside the workspace, mounted, read or built from | `mounts`, `workspaceMount`, `build`, `runArgs`; Compose `volumes`, `driver_opts`, `env_file`, `secrets`, `configs`, `build` with its Dockerfile, ignore file and SSH keys, `include`, `extends`, and a `.env` or a local feature that leads there |
| a volume of the cxz installation, or another container's | the same, `--volumes-from`, `volumes_from` |
| privileges | `privileged`, `capAdd`, `securityOpt`, devices and GPUs, in every spelling, and privileged builds |
| a namespace of the host or of another container | network, PID, IPC, UTS, user and cgroup |
| a command on the host | `initializeCommand`, with the files of the workspace it names; a Compose `provider` |
| what the image adds to these | the `devcontainer.metadata` label of the image, or of the one a Dockerfile starts from |
| what cxz cannot judge | an image that neither Docker nor its registry describes, a `runArgs` or Compose key it does not know, a feature that is not in the project, Compose files it cannot resolve |

The web marks each with the kind of access it is: a host path, a command on the
host, the host's Docker, privileges, a namespace, data that is not the project's,
or what cannot be judged. The command line shows the same list without the marks.

Compose files are judged as Compose resolves them, with `include`, `extends`,
`.env` and variables. Symbolic links and `..` are followed first. Capabilities
that Docker gives every container, volumes, published ports and mounts inside the
workspace are not asked about. On Kubernetes the same question is asked about a
project's inline [`pod_template`](kubernetes.md#pod-templates).

An answer is for that configuration and what was found in it: when either
changes, cxz asks again. For an image it goes by what the image adds, not by its
digest: most add nothing of this and raise no question, and an update that adds
the same raises none either. The question is asked before the image is pulled,
from what its registry says, and again if the image that arrives says something
else. A container that exists is started without looking at its image.

Projects trusted before cxz named these are asked once more if there is something
they were never told.

The installation's [default template and shared override](docker.md) are part of
it. Whoever sets them decides for the installation, not for each project: what
they reach on the host is in the question, under their own name, and in what an
answer is for. So when they begin to reach the host, or reach more, every project
that gets them is asked before its container starts, whatever it said yes to
before. The template that is built into cxz reaches nothing and asks nothing.

What it does **not** see:

- **What a trusted script runs in turn.** Trusting `initializeCommand: ./init.sh`
  is for the command and for the files of the workspace that it names, as they
  are now. What such a script runs or reads itself, or what `make` finds in its
  Makefile, can change without a question.
- **What changes in the last moment.** Just before the container is made or
  started, cxz reads everything again and stops if it is not what was decided on.
  The Dev Container CLI and Compose then read the Compose files, Dockerfiles and
  scripts themselves, by name, and a build takes minutes. The CLI also writes the
  configuration's lock file, as the manager and through a link: one that already
  leads out of the workspace is refused, but a process in the container that puts
  the link there in that moment is not caught.
- **Named volumes that are not cxz's**, networks, published ports, and what
  `${localEnv:…}` or a Compose variable puts into the container from the manager's
  environment.

The question is put before a start is accepted: a caller who has not said yes
starts nothing, and does not wait for a start that someone else said yes to.

### Files a project names

The manager reads the files a project names, and it can read more than whoever
wrote the names. A project's configuration therefore has to be in its workspace,
wherever its path and symbolic links lead: adding or starting a project with
another is refused, also when the file is at a default path and nobody named it,
and when the link leads to nothing the manager can see. The same goes for
`devcontainer-lock.json` beside it, which the Dev Container CLI writes. 
`cxz devcontainer render` and the web give out only files of
the workspace and what cxz made itself, and say what they leave out. The merged
Compose result is left out if any of its `include`, `extends`, `env_file`,
`label_file` or `.env` leads elsewhere, or is named by a variable or a remote
address. Such a project can still be started, once it is trusted.

### What a repository may tell Claude

Claude sessions are given the repository's `CLAUDE.md`, skills, commands and agents,
[unless that is off](skills.md#switching-it-off). Whoever can write the repository,
the agent included, writes instructions this way. They cannot allow a tool: the
repository's settings, hooks and MCP servers are never loaded, and neither is front
matter such as `allowed-tools`. What Claude had to ask about, it still has to. In a
session that you let use tools without asking, though, nothing stands between those
instructions and what the agent can do in the container.

The same holds for the library's skills and for the skills, commands and agents you
map. A skill can come from a hub, where nobody at this installation reviewed it, so
what Claude has to ask about does not depend on how a file got here. Front matter
that does more than describe is dropped from all of them, and `cxz skill list` says
[which keys](skills.md#what-claude-is-given-of-one). The scripts and the text of a
skill are not reduced. Claude's own question before it runs a command is what
stands in front of those.

### Skills from an archive

**A skill's scripts run with the rights of the session**: they can do what the agent
can in the project's container, with its files, network and credentials. cxz checks
how an archive is made, not what its scripts do. Look at what you add.

[An archive](skills.md#from-an-archive) is held to [limits](skills.md#limits) before
any of it is stored. The archive itself waits on disk, unread, and its files are only
unpacked in memory. One that was sent ahead is there only for whoever sent it: at a hub,
nobody else can name it by its digest. One with a link, a device, a setuid file or a name that leads
out of its directory is refused, not repaired. Files are stored for their
owner alone, as 0600, or as 0700 for a script; the session's user is the owner of its copy.
`SKILL.md` is [reduced](skills.md#what-claude-is-given-of-one) as any other is.

A URL is fetched by the Manager, which can reach more than whoever asked. So:

- Only `https` and only public addresses. Loopback, private, link-local, shared and
  reserved ranges are refused, cloud metadata services with them, and so is a name
  that has any such address among others. The address is checked again at the
  connection itself, so a name that changes in between gains nothing, and again
  after each redirect.
- No credential, cookie or referrer is sent, and no proxy is used. What follows `?`
  in the URL goes to the server and is not kept.
- 90 seconds, 64 MiB and two at a time.
- What was fetched is stored only with the digest somebody was shown. The digest
  says that it is the same archive, not that it is a good one.

Whoever can change the library can have the Manager do this, which includes
[program credentials](#several-people-on-one-web-gateway) with permission to
write skills. They can store a skill with scripts and have a public URL fetched. A Manager in a network
whose *public* addresses are trusted by their firewall should not be reachable for
people who are not.

### Reaching the manager from another machine

Three links, and what each one proves:

| | Who is proven | Encrypted | Credential |
|---|---|---|---|
| `ssh://` | both, by ssh | yes | your ssh key and the host key |
| `mtls://` | both, by certificate | yes | a certificate this installation signed |
| `tcp://` | the client only | **no** | a bearer token, sent on every call |

The installation holds one self-signed root, created with the manager, kept in its
state volume and never replaced. It signs two things: the relay's own certificate,
and a certificate per client. Verification ignores names and checks the chain and
the extended key usage, so a client certificate cannot be presented as the relay
and an address change breaks nothing.

The relay that listens is a separate container. It is given the manager's socket
and its own leaf, both read-only, and never the root's private key — a process on
a network cannot issue credentials. Signing and revoking happen inside the
manager, on the host.

**Any valid client certificate is the installation's owner.** There is one
capability, not per-project scoping, exactly as with the TCP token. What a
certificate adds is that it expires (30 days) and can be refused individually:
`cxz expose revoke SERIAL` applies from the next handshake on the running relay,
without restarting it or disturbing other clients. A lost laptop is one revoke
rather than a token rotation for everyone.

Enrollment over ssh carries no secret: the key is generated on the client and
stays there, and only a certificate request and a certificate cross the channel.

### Several people on one web gateway

A plain gateway has a single owner. A hub can also run for that owner alone.
A [multi-user hub](roster.md) trusts one roster tenant and its Hydra issuer.

- **The holder ID owns the data.** The browser flow uses authorization code,
  PKCE, state and nonce. The verified ID token's `sub` is the roster holder ID.
  The name and verified email are display hints. Changing either leaves
  ownership and permissions intact.
- **roster grants access.** The holder needs good standing and the tenant-wide
  app method `/cxz.Hub/Use`. The hub checks the [method grants](roster.md#bind-a-role)
  for Connect calls and subscriptions, node management and updates. A grant
  limited to a site cannot authorize all the machines on the hub.
- **Administrators** with `/cxz.Hub/Administer` can reach the hub's installation
  and configured connections. The relevant method grants still apply. Only a
  node's owner can open it. An administrator can remove another person's node
  and initiate [updates](#updates-started-from-a-hub) on consenting nodes.
- **The local owner** gets independent administrative access when
  `token_login` is enabled. This defaults off on a roster hub. Enabling it
  lets the holder of the web token sign in without roster, including from the
  hub host for update commands. Keep that file private even while disabled.
- **The hub is the only barrier between its users.** A gateway attached to a hub
  serves what arrives from it as its own owner and cannot tell people apart.
  Whoever controls the hub's process or its host controls every gateway attached
  to it. That an administrator cannot open your node is a rule the hub applies,
  not something your node enforces. Attach only to a hub whose operator you would
  give a shell on the machine.
- **A join token lets its holder be your node**, once and within 15 minutes.
  Somebody else using it gets no access to your machine. They would see what you
  do in what you take for your machine, and the real one would be refused; then
  make a new join token or remove the node.
- **An attach credential is worth the same, until it is replaced.** It is in
  `STATE/web-hub-token`, readable by its owner only. Whoever copies it can take
  the node's place, not reach the node or anything else on the hub.
- **A script's API key** must be issued by roster for this app. The hub checks
  each key through `TokenService/Introspect` and intersects its methods with
  the holder's current rights. A key with no allowed methods permits no calls.
  A scope of `node:<UUID>` limits the caller to that node and excludes
  administrator access. An empty scope leaves the holder's normal boundaries
  in place. Other scopes are refused.
- **A CLI sign-in** presents a signed access token for the configured issuer,
  API audience and public CLI client. The hub checks those and asks roster about
  the person. The refresh credentials stay on that client. One narrowed with
  `--allow` is a roster API key marked as a sign-in.
- **Programs** may read `/hub/nodes` and `/hub/updates` and use permitted
  Connect POSTs, including connection discovery. The hub refuses browser
  sign-in, node changes, key management, update requests, host settings,
  interactive agent logins, terminals and editors through these credentials.
  Even a narrowly scoped session method may let someone instruct an agent
  that can run commands. Limit each key to the [methods and node](web.md#a-key-for-a-script)
  it needs. Keep the client's `STATE/hub-sign-ins/` private. A key can outlive the client login. Revoke it
  in roster or in the hub's **Access tokens** section when a machine is lost.
- **Revocation affects live access.** The hub subscribes to
  `SyncService/Watch` and refreshes affected holders. It rechecks people
  with nodes, browser sessions or active program calls when the stream
  reconnects and every 30 seconds. A grant change can end a browser session.
  The hub also revalidates active program calls. Signing out everywhere at
  roster ends browser sessions and CLI sign-ins. It does not end a key made for a
  script, which is revoked by itself. Revoking a key through this hub
  cancels its in-flight calls here immediately. A lost
  notification or an unavailable directory can delay a refresh.
- **Withdrawal of admission** ends the person's sessions, disconnects their
  nodes and refuses new attachments. A failed directory check during a
  refresh also suspends access. Records are retained. Restoring admission
  lets the nodes reconnect. Removing a node or revoking its key is separate.
  Make offboarding changes in roster so the hub hears them. Logging out of
  the hub ends that browser session and leaves the issuer's session alone.
- **Trust roots have distinct roles.** `oidc.ca_file` extends the hub's
  system trust for the issuer and account app. `roster.ca_file` supplies
  the roots for the roster gRPC connection. Trusting a private issuer CA
  gives its operator the ability to answer as the issuer. Neither setting
  changes how a node verifies its hub.
- **The hub writes to nodes on its own initiative.** It keeps its users'
  [skills](skills.md#skills-kept-at-a-hub) and adds, replaces and erases them on
  their nodes with nobody at a browser. That is no new authority, since a node
  already serves whatever its hub asks as its owner, but it is a new way to use
  it: a skill may hold scripts, and an enabled one is in every session of every
  node of that person. So whoever gets into somebody's hub account, or into the
  hub's `hub.db`, can put instructions before their agents on all their machines.
  Such a skill cannot have Claude use a tool
  [without asking](#what-a-repository-may-tell-claude).
  Only its owner can manage a skill; administrators have no access to anybody
  else's.
  What was edited on a node is not overwritten without its owner's say.
- **It does the same with [accounts](accounts.md#accounts-kept-at-a-hub)**, and
  only with what describes them. It adds, renames, pins and retires them on their
  owner's nodes. It never erases one, never logs one in or out, and never asks for
  or receives a credential; it asks whether there is a login, and is told yes or
  no. Whoever gets into somebody's hub account can take their accounts out of use
  on every machine, which can be undone, and clear the pin, after which a login
  may reach another provider account unnoticed.
- **It can start updates of nodes that agreed to that**, and of no other; see
  [below](#updates-started-from-a-hub).
- **Protect the hub state.** Its dedicated `state_dir` keeps holder IDs,
  display names and verified email addresses, node records, hashes of join
  and attach credentials, skills and staged uploads, account descriptions
  and update history. Never put a secret in a skill. Browser sessions live in
  memory. roster keeps the API keys' records and app role bindings. Keep the
  hub's roster service key and OIDC client secret outside this directory.
  An agent's login credentials stay on its node.

### Updates started from a hub

A node takes [updates from its hub](updates.md#updates-started-from-a-hub) only after
its own host agreed to that one hub. The setting is not changed through a hub: the
node's gateway refuses it there, as well as pausing and resuming updates.

Whoever takes over the hub, or an account on it, **can**, on nodes that agreed:

- choose when a node updates, and to which newer release of its channel, among them one
  with a known fault that a later release corrects;
- withhold updates, by not asking or by cancelling, and lie to people about versions;
- see each node's version, channel, number of projects on another build, and number of
  turns it waits for.

They **cannot**, with this:

- bring a program of their own, or name an address or a path. The version is a word that
  the node checks for its form, looks up in its own release source and verifies by
  checksum, platform and build revision;
- downgrade a node, change its channel, or get past a pin;
- interrupt a running turn;
- update a node that did not agree, or agreed to another hub.

That limits this feature, not the hub: a hub that was taken over still
[acts as the owner](#several-people-on-one-web-gateway) of every node attached to it.

- **Who may ask** is checked when the request is made and again at delivery.
  A roster holder needs `/cxz.Hub/Updates` and must own the node or have
  `/cxz.Hub/Administer`. A local owner can administer updates with
  `token_login` enabled. The node records who the hub says asked.
  App keys and CLI sign-ins can only read status.
- **A request is good once.** It has a random id, the installation it is for and an
  expiry of 24 hours. The node remembers the ids it has seen, across restarts, and
  refuses one for another installation, one that expired, and one with an expiry further
  away than that.
- **One at a time.** A request that meets an update under way, by itself or by another
  request, is refused.
- **Reasons** that a node gives name no path of its host and no project.
- **Both sides record** requests, refusals and results, without credentials.

### Changing the host from a browser

A browser's session is a weaker credential than a shell on the host: it lasts up
to twelve hours in a program that runs other people's pages, and whoever has it
needs nothing else. So a browser changes what belongs to the host only if
[`host_changes`](web.md#changing-the-host-from-a-browser) is on in that
gateway's own `web.json`. It is off by default, and nothing a browser can do
turns it on.

With it on, a change also needs all of this:

- **A live session of the installation's owner.** At a hub that is an
  administrator for the hub's own installation, and for an attached node its
  owner. An administrator of the hub cannot change somebody else's node.
- **The gateway's exact origin** on the request, as for every other change.
- **A browser.** The hub refuses both reading and changing these settings
  with a roster app key or a CLI sign-in.

What it lets a session do is a fixed list of settings and actions. None takes a
command or the path of a host file, and none answers with a token or a key.
These stay on the host whatever the setting: switching, pinning or applying a
cxz version, logins and tokens, certificates and keys, uninstalling and purging.

Turning it on for a node trusts the hub with it too: the node sees only that its
hub asks, and takes the hub's word for who. Changes, and refused attempts, are
[recorded](web.md#changing-the-host-from-a-browser) by the gateway with who asked,
from which address, and what; contents are not. The record outlives the gateway's
container, which has the directory of it as one of the few things it can write. It
tells what came in through the gateway. It is no evidence against somebody who has
taken over the gateway itself, or the host: either can rewrite it.

A refusal, or a change that failed, does not tell what the host has. The message of
Docker, Compose, Git or a file operation is shown without the host's paths, and
only its first line. What is wrong with `settings.jsonc` or `web.json` is said on
the host only. A Compose file that cannot be resolved is explained by its own text;
if the reason is a value, an `.env` or another file of the host, the page says
that and no more.

The shared Compose override and the default template are given to every project's
container. So whoever [saves them here](web-settings.md#devcontainer-defaults) is
shown what they newly reach on the host and has to agree, and the log names each
of these. That is a guard against a mistake, not against a stolen session: that
one can agree too. It is not a project's yes: each is still
[asked](#what-the-trust-check-sees) before its container starts with it. What
would make the host itself disclose something is refused in any case: a file or a
variable of its environment that Compose would read, and a command that runs
outside a container: `initializeCommand` and a Compose `provider`. A variable that
the host already uses there cannot be put in another place either. The engine's
override takes no variable of the environment, for the same reason. Neither file is
read or written through a symbolic link: one that somebody put there is edited on
the host.

The Docker engine's start, stop and cleanup are older than this setting and do not
depend on it.
Starting the engine uses the settings its host has saved: a gateway
[refuses others](#what-a-browser-or-an-access-token-cannot-set) whether this is on
or not.

## Journals contain your source

Raw journals hold everything the agent saw and did, including file contents it read
and commands it ran. They can contain secrets your code contains.

**Do not publish them.** That includes pasting them into issues. `/details` and the
transcript show abbreviated views; `cxz session events` does not.

## /@redact

Pasting a complete recognized GitHub token or signed JWT into the conversation
composer automatically inserts a Secret chip, including short tokens that would
otherwise remain inline. Detection runs locally before draft persistence or
ordinary attachment upload. Only surrounding whitespace is ignored for matching;
the secret file preserves the original pasted bytes. Text containing a token
inside prose, code, JSON or an environment assignment is not detected. Question
answer fields and file uploads retain their existing behavior.

The browser and TUI share `internal/secretpaste/patterns.json`. Add portable
regular expressions there; both clients require a whole-string match. GitHub
rules check the documented prefixes, token character sets and a minimum suffix
length rather than pinning a total length. JWT recognition also decodes the
header and payload as JSON objects and requires a nonempty string `alg` header.
It covers Kubernetes ServiceAccount tokens without relying on the incidental
`eyJhbG` prefix. Recognition does not verify signatures, expiry or credentials
against a remote service. Format-matching expired or example tokens are still
treated as secrets.

Browser preparation immediately inserts a safe placeholder and blocks Send until
the secret file is ready. The chip uses a fixed six-character slot, showing a
CompactNumber percentage such as `  099%` while preparing and `Secret` afterward.
Progress is capped at 99% until the server acknowledges storage. It uses the
same authenticated Connect RPC with XHR for upload progress. Ready chips show
only `Secret`; internal IDs remain internal. Failure, cancellation or an
unavailable session never
falls back to a normal upload or plaintext draft: remove the failed chip and
paste again. Refresh interrupts pending preparation; a ready file reference can
be restored for the same run. The existing 64 KiB secret limit and session/run
binding apply. TUI secrets are kept in memory until Send, like `/@redact`.

Opening a browser Secret card reads the temporary file through the existing
project Download API, with a 64 KiB limit and the same session/run binding.
The body contains only its value, blurred until dragged/selected. Clearing the
selection or losing window focus conceals it again. Blur is a visual privacy
affordance; the open card holds its plaintext in memory. Closing the card aborts
pending reads and drops its transient value; previewing does not persist it in
drafts or ordinary attachment storage. Expired files show an error.

The card's Expand button requires a second confirmation click. Confirming
explicitly converts that occurrence into ordinary editable text: the raw value
then enters the draft and, if sent, the prompt and conversation record. Closing
the card or canceling confirmation keeps the file reference. An edited draft
cannot be overwritten by a stale preview.

Format references:

- [GitHub token formats](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/about-authentication-to-github#githubs-token-formats)
- [Kubernetes ServiceAccount tokens](https://kubernetes.io/docs/reference/access-authn-authz/authentication/#service-account-tokens)
- [JWT format](https://www.rfc-editor.org/rfc/rfc7519.html#section-3)

`/@redact` keeps a secret out of the journal. You reference a value, the helper
writes it to a temporary file inside the container with the remote user's
permissions, and the journal records the reference — not the value.

The temporary file's lifetime is independent of your connection: it is cleaned up on
helper start and by explicit deletion, not when the TUI closes. It lives inside the
project container, readable by the project's remote user, which means **anything
running as that user in that project can read it** — including the agent.

`/@redact` protects the durable record. It does not protect the running container.

### Which connection may carry one

The helper that writes the file runs in the project container, reached through
the engine. A client on the daemon host starts it itself, so the secret never
goes near a network. A client connected over `ssh://` cannot, so the manager is
asked to write the file instead — the secret crosses the ssh connection, which
encrypts it.

A client connected over `mtls://` is in the same position as an ssh one: the
link is TLS to a peer whose certificate this installation signed, so the manager
is asked to write the file and the secret is encrypted on the way.

Over the exposed plaintext TCP surface it is refused. That link is authenticated
**plaintext**, intended for a tunnel, and cannot be told apart from a local
client on the daemon side, so the refusal is the client's: connect over `ssh://`
or `mtls://`, or put a tunnel under the TCP endpoint and use it for the shell as
well.

## Unsent drafts

A draft left in the TUI is kept in plain text in `STATE/drafts` on the client, with
the pasted text in it, readable by its owner only, for up to 90 days. The body of a
`/@redact` secret is never written there; a secret typed as ordinary text is. See
[drafts](tui.md#unsent-drafts).

## Diagnostic recordings

`F9` recordings contain sanitized navigation sequences, decoded key categories,
focus and cursor changes, event types and render timings. They **exclude** typed and
pasted text, conversation content, credentials and raw screen output.

They are written locally; `/record status` shows the path. Review one before sharing
it — the exclusions are deliberate, but the file is still about your session.

## Deleting things

`cxz uninstall` removes the manager only. Projects, volumes, conversations and
credentials stay.

`cxz session erase --yes` permanently deletes one session: journal, agent profile and credentials, uploads,
published memories and the record with its title. It runs from the host client only
— an agent inside a project cannot erase the history it can read.

`cxz purge` is the installation-wide one, and deletes every conversation and
credential. Neither revokes tokens at the provider — do that yourself. See
[projects and sessions](projects.md#deleting-a-session).

## Backups

Back up the state volumes **and** your workspace. A conversation is a SQLite file of
its own, `conversation.db`, with recent commits possibly still in the
`conversation.db-wal` beside it: copy the two together, or while the session is
stopped. The installation's own databases hold what no conversation does —
resource metadata and audit history — so back up all of it. See
[history](history.md#backups).

A backup outlives the limits that remove records from a session. What was removed
from the session since is still in it.
