# Updates and versions

cxz has several pieces that can be at different versions: the **frontend** you
typed into, the **manager**, each **project runtime**, and each session's
**supervisor** and agent. They update independently and in that order.

## Installing v0.2.0

Start a fresh installation for v0.2.0. Docker projects now use storage owned by
the manager, and the conversation store requires split checkpoints. There is no
conversion from v0.1.x. Keep the old installation and its volumes if you need
its data. Back them up before making changes.

Channel updates reject incompatible state formats before replacing a binary.
An older client may report an incompatible release when checking for updates.
Do not force a switch across this boundary with a version pin or by replacing
the manager image. Use a new state directory and fresh volumes for Docker,
a new namespace for [Kubernetes](kubernetes.md#install), and a fresh
`state_dir` for a hub. Install matching clients and gateways.

## Channels

```sh
cxz use @edge      # latest main build that passed CI
cxz use @stable    # latest published release
cxz use v0.2.0     # pin a compatible installation to this version
cxz use            # what is running, which channel, pinned or not (JSON)
cxz use --unpin    # release the pin; nothing restarts
```

`@stable` picks the highest release version, excluding drafts and prereleases.
`@edge` uses a list published only after all four platform binaries and a
digest-pinned manager image exist for the same commit. Branch names are not
accepted.

`cxz use` verifies checksum, platform and build revision before replacing anything.
It needs no Go and no source build tools.

**Choosing a channel explicitly is immediate and forceful.** On a Linux host it
replaces and restarts the frontend, the manager, running project runtimes and
running session supervisors and agents, plus installed running web gateways and relays.
It does not wait for idle, so **work in progress is interrupted**. Conversations reopen with their history in a new run and
the last input is not resent. Sessions already stopped stay stopped. Project
containers and data volumes are not recreated. It does not change the provider CLI
versions.

Explicit switching allows downgrades. Automatic updating does not.
A release from before a Claude account could keep one token cannot use such an account:
before you go back to one, set it to
[a login for each session](accounts.md#changing-how-a-claude-account-logs-in).

## Automatic updates

This section is about Docker installations. On Kubernetes the manager is never
updated by cxz: its version is its Deployment's image tag. See
[Kubernetes updates](kubernetes.md#updates).

Unmodified builds descended from published `main` update themselves on the channel
you selected. Checks are daily; the apply queue re-evaluates safety every 30
seconds. Modified builds and builds that are not ancestors of published `main` are
never replaced automatically.

A manager on such a build does not replace project runtimes either, and neither
does one whose updates are paused. A project that was running when you installed
the build keeps its old runtime, and its sessions keep the format that runtime
records, until you replace it with `cxz project recreate PROJECT` or it next
starts. `cxz self-update status --server` names those projects in the reason and
lists them, with the command, in `outdated_runtimes`; `cxz project ls --format
json` has `runtime_outdated`, and the web marks the project's state.

```sh
cxz self-update status      # frontend policy and state
cxz self-update check       # re-read the manifest; does not restart
cxz self-update disable
cxz self-update enable
```

Add `--server` **on the Linux host** for the manager's own policy. Attaching a
remote frontend does not change server policy, and a frontend update does not carry
a server-side fix.

Who starts the manager's updates is a [setting of its host](#updates-started-from-a-hub).

An interrupted project-runtime update resumes its captured transaction. If the
old runtime disappeared before readiness was confirmed, recovery restores the
old binary first. An already healthy recorded replacement is finalized without
another restart, and rollback does not wait for idle. Fresh forward replacement
still requires idle admission; supervisors and agents are not restarted by this
runtime recovery.

Automatic recovery has a persistent budget of five attempts: after transient
failures it waits 30 seconds, one minute, two minutes, then four minutes. The
Manager stores this budget beside each project manifest, associated with the
container and transaction, so replacing the Manager or checking another release
does not reset it. A Manager interrupted during dispatch leaves its attempt
counted and reserves up to five minutes for the interrupted pass to finish.
Readiness waiting does not consume failure attempts. Invalid ownership,
expired leases and identity/verification failures stop automatic recovery;
retries also stop when no safe window remains within the maintenance lease.
Completion-only acknowledgement of a newly observed healthy recorded runtime
can still run after the repair budget stops, but cannot launch or stop a process.

`cxz self-update status --server` includes `runtime_recoveries`, with each
project's phase, last observed runtime availability, attempt count/limit, last
and next attempt, and error code/reason. After resolving the cause, on the
**Linux installation host**:

```sh
cxz self-update retry --server --project PROJECT
```

`PROJECT` accepts a project ID, unambiguous name, or workspace path. This resets
only that project's scheduling budget for the next rollout pass. It does not
clear the runtime transaction, renew a lease, bypass idle or identity checks, or
restart agents. Unknown and ambiguous project references are refused.

What waits for what:

| | Replaced when |
|---|---|
| **Manager** | Every running session in the installation is safely idle |
| **Web gateway / relay** | After the manager changes image, if installed and running |
| **Project runtime** | That project's sessions are safely idle, or an explicit `project recreate` |
| **Supervisor / agent** | That session has been safely idle for five minutes |
| **CLI and TUI on your machine** | The next `cxz chat`; an open conversation is not interrupted |

**`cxz self-update` does not wait for any of that**, and `cxz use` does not
either: they replace what is installed and restart it. Automatic updating is for
picking a build up when nobody is looking; when you want a particular build on
now -- deploying a fix you just merged, for instance -- ask for it directly
rather than waiting for the rollout to find a quiet moment.

A conversation left open downloads a new release and says so. The next one opened
starts on it; if it cannot be installed, `cxz` says why and carries on with the
version it has. See
[updates while a conversation is open](tui.md#updates-while-a-conversation-is-open).

Safely idle includes that nothing is running under the agent, which is read
from the process tree rather than taken on trust. Two kinds of process are
ignored, because they live exactly as long as the session does and so say
nothing about whether a turn is in flight: cxz's own MCP bridges, and a
provider's long-lived helper -- today that is `codex-code-mode-host`, named in
`supervisor.providerHelpers`. A refusal says which process it is waiting for,
so a helper that belongs on that list can be told apart from work that does
not. One that is missing from the list blocks every update of the installation
for as long as the session exists, and `cxz self-update` is the way past it
until it is added.

The waits can be shortened where they are being tested, which is the only
reason to:

| | Default | |
|---|---|---|
| `CXZ_UPDATE_IDLE` | 5m | How long a session must be quiet |
| `CXZ_UPDATE_REFUSED_INTERVAL` | 10m | How long the rollout waits after a refusal |
| `CXZ_UPDATE_FAILURE_INTERVAL` | 24h | How long it waits after a failed release |
| `CXZ_UPDATE_TICK` | 30s | How often the rollout looks whether it can go on |

They are read by the process that enforces them -- a session supervisor for the
first, the manager for the others -- so set them where that process will see
them. A value that cannot be parsed, or is not positive, is ignored.

Preserved across each: project containers, state volumes, session and run identity
(a supervisor replacement makes a new run), account and model, and the journal.

A stopped session is never started just to update it; it picks up the new
supervisor on the next explicit resume.

Active work always wins. Tools running, background tasks, child processes, pending
approvals, a settings change in flight, or simply not being able to tell — all of
them defer the replacement.

## Updates started from a hub

A machine [attached to a hub](web.md#attaching-your-own-machine-to-a-hub) can have
its updates started there instead of by itself. Its host chooses, and joining a hub
changes nothing:

```sh
cxz self-update mode --server            # who starts updates here
cxz self-update mode --server self       # it looks daily and updates by itself; the default
cxz self-update mode --server hub        # only the hub it is attached to starts them
cxz self-update mode --server manual     # only this host does
```

`self` and `manual` are what `enable` and `disable` set. `hub` agrees to one hub, the
one in `web.json` or `--hub ORIGIN` before the mode; after attaching to another, agree
again. The same choice is in the installation's
[own web settings](web-settings.md#automatic-updates) where `host_changes` is on, and
is refused when that page is opened through a hub.

At the hub, an owner can request updates on their nodes and an administrator
can request them across owners. On a [roster hub](roster.md#bind-a-role),
the requester needs `/cxz.Hub/Updates` and, for another person's machine,
`/cxz.Hub/Administer`. The hub checks again at delivery. Use the
[browser](web.md#updating-nodes) or, when the local owner's `token_login`
is enabled, the [hub host](cli.md#updating-the-nodes-of-a-hub). Device logins
and app keys permit reading status only.

- **The hub only names a version**: a release tag, or the newest of the node's channel.
  The node downloads it from its usual release source and verifies it as it does for
  an update by itself. No program, address or path comes from the hub.
- **The node decides.** It refuses a version that is not newer than its own, one its
  release source does not have, and one its channel does not allow. A tag can be named
  on `@stable` only; `@edge` offers its currently published build. It also refuses
  while it is pinned, runs a build of its own, was installed with
  `CXZ_AUTO_UPDATE=0`, or has an update under way. The hub shows why.
- **Running turns are waited for**, as always. The hub shows for how many.
- **It counts as done** when the manager runs the new version and is healthy. Project
  runtimes and sessions follow [as they become idle](#automatic-updates); the hub shows
  how many projects still run another build.
- **All nodes** are updated one at a time, attached ones first. The first that fails or
  refuses stops the sequence and the rest are skipped. One that expires or is cancelled
  does not stop it.
- **A node that is not attached** is asked when it comes back within 24 hours. After
  that the request expires, also at a node that still waits for a turn.
- **Cancelling** works until the node begins to replace its manager.
- A manager that restarts in the middle carries on with the same request and does not
  begin it twice. A node that says nothing for 30 minutes after a request ended for it
  is shown as failed.

The hub does not update itself this way: use `cxz use` or `cxz self-update` on its host.
A node on Kubernetes is shown with its version and as managed by its deployment.

The host stores its choice as `mode` in `cxz-update-policy.json`.
The `hub` mode also records the exact origin that received consent. A new
installation defaults to `self`. An invalid policy blocks updates until the host
sets a valid mode.

What a hub that somebody took over can do with this is in
[security](security.md#updates-started-from-a-hub).

## Web gateway and relay updates

With server automatic updates enabled, each rollout pass compares installed,
running web and relay containers against the **running manager's image**, even
when the release channel is unavailable. This also repairs existing installations
whose host `installation.json` still names the image from an earlier install.
Stopped or removed services stay stopped or removed.

Replacement preserves the installed container's command, environment, published
ports, read-only token/TLS mounts, state-volume subpaths and security settings.
It verifies ownership and role, checks the target command before stopping the old
container, and probes the replacement before removing the backup. Failure restores
the old service and the next pass retries; a gateway replacement requires browser
users to sign in again. A sibling failure does not roll back a healthy manager.

Check [the conversation format](history.md#conversation-format) before rolling
back. A build that cannot safely continue a session refuses to write to it.

The manager writes recovery intent only to its state volume, under
`network-services/`. It never writes the host installation directory. Interrupted
swaps are recovered under the same volume's `network-services.lock` before another
replacement or a host `web`/`expose` up/down operation. Host operations acquire
`install.lock` first, then hold the volume lock through a disposable container;
automatic rollout holds `rollout.lock` before the volume lock. The holder mounts
only the state volume and releases the lock when its caller disconnects.

`cxz self-update status --server` includes a live `network_services` snapshot with
manager/service images, running state and `needs_refresh`. The last reconciliation
result and any failures are retained at `update.network_services`. Status stays
observable while updates are paused; pausing does not itself reconcile services.

## Building from source

On **Linux**, `cxz self-update` fetches `main` and builds it in Docker, then
replaces the local executable and the installed manager. `--ref` takes a branch, tag
or commit; `--client-only` skips the manager. Docker Buildx and a Linux builder are
required; host Git and Go are not. Builds are verified before replacement and the
previous executable is kept. Running sessions continue. An installed, running
web container is then recreated using the updated Manager image; its saved web
configuration is preserved. Browser users sign in again, but agents continue.
Stopped or absent web containers stay stopped/absent. See [web setup](web.md).

`self-update` checks the **installed manager's own revision** before reporting
success, by asking the container binary rather than trusting the host CLI. An
installer that reused a cached image cannot report a successful update.

Protected locations such as `/usr/local/bin` are handled by a Docker root installer,
which preserves ownership and permissions after confirming Docker sees the same
directory.

On **Windows**, `cxz self-update` downloads the latest tested `main` build from the
`edge` release. No Docker, Git or Go. Checksum, platform, build information and
version are checked before replacing `cxz.exe`, and `cxz.previous.exe` keeps the old
one. `--ref vX.Y.Z` takes a published tag.

## Rebuilding the manager image

On `@edge` or `@stable`, `install --recreate` builds the manager image with the
**current** CLI rather than reusing the image from when the channel was selected. An
explicit `--image`, and a pinned release, keep the image they name.

`install --recreate` then moves a running web gateway and relay to the new image.
The manager it just started does the same by itself, so the command waits for it,
up to 90 seconds, and up to 30 more for a slow Docker to answer. If the lock is still
not free, the install has succeeded and exits 0: it prints a warning naming what
was not moved, with `cxz web status` or `cxz expose status` to check it and
`cxz web up` or `cxz expose up` to finish. A paused update policy leaves that last
step to you. A gateway that was replaced and failed to start is still an error.

Building with the current CLI matters after a `self-update`: without it,
refreshing the manager could quietly reinstall the version you were trying to
leave.

## Pinning

A pin blocks `self-update` and blocks `install` with a different image. Automatic
updating respects it. `--unpin` restores the channel and policy you had before.

Selecting a channel clears a pin, so you do not need to unpin first. To install a
manager for the first time while the client is pinned: unpin, install, pin again.

## Recovering a failed switch

Files and images are prepared first; only then are requests blocked and components
replaced. The resolved plan is written to `use-plan.json`, and completed steps to
`use-transaction.json` and each project's `use-project.json`.

**Re-run the same command.** It completes the build it originally chose, even if a
newer one has since appeared, and does not restart components that already finished.
While a transaction is incomplete, choosing a different version or unpinning is
refused. The previous manager container is left stopped as
`-before-use-<transaction>`.

A target that cannot read the current database version is refused before anything
stops. Releases that change data formats need their own compatibility check.

An open conversation sharing the same client state notices the switch and restarts
itself on the same session, and keeps [unsent drafts](tui.md#unsent-drafts). Older frontends without that support must be reopened by
hand. Clients on other machines, and hosts reached over SSH, each run `cxz use`
themselves.

## Diagnostics

```sh
cxz version
cxz use
cxz self-update status [--server]
cxz manager doctor
cxz project logs PROJECT
```
