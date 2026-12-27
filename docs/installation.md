# Installation

**Coming from v0.1.x?** v0.2.0 requires fresh state. Keep the old installation
and its volumes separate. Read the [compatibility notes](updates.md#installing-v020)
before installing.

For a cluster, follow the [Kubernetes installation guide](kubernetes.md#install).
It covers standalone and hub-connected installations, including how to reuse
an existing ClickHouse server. The steps below use a Docker host.

## What gets installed

```sh
cxz install --workspace-root /absolute/path/holding/your/projects
```

This builds a manager image, starts it as a background container, waits for its
API and returns. The manager owns everything cxz creates: project containers,
state volumes, the shared Docker engine and an ownership identity that marks them
all as belonging to this installation.

Your host needs Docker and the `cxz` binary. It does not need Node, the
devcontainer CLI, Claude Code or Codex — those live in containers cxz manages.

`cxz manager serve` runs the same server in the foreground. That is for developing
cxz itself, not for installing it.

## The installation root

The manager creates a self-signed root in its state volume the first time it
starts, and never replaces it — not on `install --recreate`, not on a version
switch. It is what signs certificates for clients that connect with `mtls://`,
and what those clients pin. Nothing else uses it, and nothing outside the manager
holds its private key. `cxz expose status` prints its fingerprint; see
[remote access](remote.md#mutual-tls-on-your-own-network).

## Installation ID

The manager gives itself a random ID the first time it starts, in
`installation-id` of its state, and reports it as
`InstallationService.Version().installation_id`. It is how a client that reaches
one installation by two addresses, or lists it under two names, can tell that it
is one; [usage of all connections](web.md#usage-of-all-connections) goes by it.

- An upgrade, `install --recreate`, `uninstall` followed by `install`, a new
  gateway and a change of address or owner all keep it. A new state has a new one.
- It is made from nothing about the host, and it is not a secret: anyone who may
  use the installation can read it. It gives access to nothing.
- It goes where the state goes. After copying a state to run a **second**
  installation from it, remove `installation-id` from the copy and restart that
  manager, or the two are counted as one.
- A file that does not hold an ID is left alone and none is reported. The
  manager's log names it; removing it and restarting makes another.

## Optional web gateway

`cxz web up` installs a separate background container for browser access. With
nothing configured it writes its own configuration and token and serves
`http://127.0.0.1:7350`, which a desktop browser treats as a secure origin;
reaching it from another machine needs an `https` origin and a certificate. See
[web setup](web.md) for local owner sign-in, configuration precedence and
updates. For several people, [set up a roster hub](roster.md).
`cxz web down` removes only the container and retains its configuration.

## The workspace root

Every project must resolve to a path under `--workspace-root`. Bind mounts are
resolved by the **Docker engine**, which is not always the machine you typed the
command on — with Docker Desktop or a remote engine it is a different filesystem.
Paths outside the root fail rather than silently mounting the wrong thing. The
error names the root, as it does for a path that does not exist, is not absolute
or is not a directory.

Reinstalling with a different root does not move existing projects.

## Client state

The client keeps a small state directory: a locator pointing at the installation,
plus your own settings and recordings. It does not hold conversations.

Default: `$XDG_STATE_HOME/cxz`, else `~/.local/state/cxz`. Override with
`--state`, before the subcommand:

```sh
cxz --state /private/client-state project up .
```

Use the same state directory for every command against one installation.

## Devcontainer configuration

`cxz up .` reads the directory's `devcontainer.json` and delegates images,
Dockerfiles, Compose, features and lifecycle hooks to the official devcontainer
CLI. It does not reuse a container VS Code already started.

- **No configuration**: you get the installation's
  [default devcontainer](docker.md#the-default-devcontainer) — your own template
  if you wrote one, otherwise the built-in one.
- **Several configurations**: interactive runs ask; scripts pass `--config`.
- **Changed configuration**: existing containers need recreating before it applies.

The remote user needs write permission on the workspace. cxz respects an explicit
`remoteUser` and will not quietly rewrite file ownership or remap an existing
user's UID — if your host UID is not the image's usual 1000, adjust the
devcontainer.

See [containers and Docker](docker.md) for the shared Compose override and extra
host mounts.

## Remote Docker engines

The installer accepts a Unix socket or a reachable non-TLS TCP engine. SSH and TLS
engine endpoints are not implemented.

**Never expose Docker's unauthenticated API to a network you do not trust.** An
engine endpoint is root on that machine.

## Configuration trust

Devcontainer configuration can run host-side initialization, mount paths of the
host and ask for elevated settings. When startup needs that trust, cxz stops, lists
[what is asked](security.md#what-the-trust-check-sees) and offers an inline
**Exit / Trust** choice; `--trust-config` answers it in advance. The answer holds
until the configuration, or what it reaches, changes.

After an update that made cxz name more of this, a project trusted earlier may ask
once more. `cxz project recreate --yes @all` does not prompt: a project that has a
question is left without a container and reported. Read its configuration and start
it with `cxz up`, or pass `--trust-config` if you have read them all.

Trusting a configuration means you have read it. It is not a sandbox — cxz is not
protecting you from a hostile `initializeCommand`.

`cxz up -x` (or `--exit-on-error`) returns errors instead of prompting.
Non-interactive and `--format json` commands never prompt.

## Verifying an installation

```sh
cxz manager doctor      # installation health
cxz project logs web    # provisioning output for one project
cxz version
```

## Removing it

```sh
cxz uninstall           # removes the manager and optional web gateway; projects, volumes and history stay
cxz purge --dry-run     # lists everything deletable
```

`uninstall` is safe. `purge` is not — see [projects and sessions](projects.md#purge).
