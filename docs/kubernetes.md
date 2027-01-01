# cxz on Kubernetes

The manager runs as a Deployment in a namespace of its own, and every project is
a pod with its own persistent volume. The scheduler places each project pod on a
node with room for its resource requests, so two projects compiling at once no
longer share one machine's CPU and memory. Sessions are processes inside their
project's pod, as they are in Docker. The design record is
[kubernetes-projects](plans/kubernetes-projects.md).

The Kubernetes backend has its own project settings. A project is an image, a
user, a volume size and resources; it is not a devcontainer, and nothing is
translated from one. [What a devcontainer has and this does not](#devcontainer-settings)
is refused, not ignored.

## Install

For v0.2.0, start with a new namespace and fresh volumes. See the
[compatibility notes](updates.md#installing-v020) before replacing an older installation.

Use one namespace per installation. Choose **worker** to open this cluster
from an existing cxz hub or **standalone** to use it directly. Both run a
manager, web gateway, usage collector and ClickHouse. All Services are
ClusterIP. Neither installation needs an Ingress, a public IP or a free
NodePort. To host the hub itself, see [Several people on one gateway](#several-people-on-one-gateway).

You need Git, OpenSSL and `kubectl` with Kustomize support. Check
`kubectl config current-context` before creating anything. The cluster needs
a default StorageClass for two 10 GiB ReadWriteOnce volumes and 20 GiB per
project, or [set your own storage](#customize-the-installation). Nodes must
be able to pull the images. A worker also needs the cxz CLI on a machine
that can reach the hub and outbound HTTPS from the gateway pod to that hub.

### Prepare the namespace

Run once in a shell, keeping the variables for the next step. For an
[existing ClickHouse](#the-usage-database), leave out the
`telemetry-password` line and follow that example before deploying.

```sh
ns=cxz
manifests=https://github.com/lesomnus/cxz//deploy/kubernetes
ref=main
kubectl create namespace "$ns"
{
  printf 'owner=%s\n' "$(openssl rand -hex 12)"
  printf 'web-token=%s\n' "$(openssl rand -hex 32)"
  printf 'telemetry-password=%s\n' "$(openssl rand -hex 32)"
} | kubectl -n "$ns" create secret generic cxz-manager --from-env-file=/dev/stdin
```

Keep this Secret with the manager's volume. The 24-hex-character `owner`
identifies the installation's resources, `web-token` signs the local owner in
and `telemetry-password` is the bundled database password. Back up the Secret
securely and reuse it on upgrades. You can also provision the same keys with
a secret manager. Keep all credentials out of Git.

### Worker connected to a hub

On the hub, open **Settings → Connections → Add node**. Pick a name and copy
the one-time join token. It expires in 15 minutes. Set `hub` to the exact
HTTPS origin, including any nonstandard port. Paste the token when
`cxz web join` prompts. [Check what access the hub gets](security.md#several-people-on-one-web-gateway)
before joining. For a private CA, use the [next variant](#private-hub-ca).

```sh
hub=https://cxz.example
credential=$(cxz web join --print "$hub") &&
  printf '%s' "$credential" | kubectl -n "$ns" create secret generic cxz-hub \
    --from-literal=origin="$hub" --from-file=token=/dev/stdin
unset credential
```

Check that the Secret was created. Its `token` is the reusable attachment
credential returned by the hub. The one-time token has been consumed.
Keep the worker Secret in the worker namespace, separate from the hub's own
Secrets. To reuse a database, continue with [the external example](#the-usage-database).
Otherwise apply the [worker](../deploy/kubernetes/worker/kustomization.yaml).

```sh
kubectl -n "$ns" apply -k "$manifests/worker?ref=$ref&submodules=false"
```

#### Private hub CA

Use these commands in place of the two blocks above. Both the joining CLI
and the pod need the CA certificate in PEM format. The
[private CA overlay](../deploy/kubernetes/examples/private-ca/kustomization.yaml)
tells the gateway where the Secret mounts that certificate.

```sh
hub=https://cxz.example
ca=/path/to/hub-ca.crt
credential=$(cxz web join --print --hub-ca-file "$ca" "$hub") &&
  printf '%s' "$credential" | kubectl -n "$ns" create secret generic cxz-hub \
    --from-literal=origin="$hub" --from-file=token=/dev/stdin --from-file=ca.crt="$ca"
unset credential
```

Once the Secret exists, apply the private CA overlay for a bundled database.
For a shared server, follow [the external example](#the-usage-database).

```sh
kubectl -n "$ns" apply -k "$manifests/examples/private-ca?ref=$ref&submodules=false"
```

### Standalone

Skip the hub steps. The [standalone overlay](../deploy/kubernetes/standalone/kustomization.yaml)
only needs `cxz-manager`.

```sh
kubectl -n "$ns" apply -k "$manifests/standalone?ref=$ref&submodules=false"
```

### Verify the installation

```sh
kubectl -n "$ns" rollout status deploy/cxz-telemetry-db   # bundled database only
kubectl -n "$ns" rollout status deploy/cxz-manager
kubectl -n "$ns" get pods,pvc,svc
kubectl -n "$ns" exec deploy/cxz-manager -c manager -- cxz --state /var/lib/cxz project ls
```

An empty project list is expected. For a worker, wait for the node to appear
as attached under **Connections** and choose **Open**. If it stays offline,
check `kubectl -n "$ns" logs deploy/cxz-manager -c web` for DNS, certificate or
[proxy](web.md#attaching-to-a-hub-through-a-forward-proxy) errors.
To replace a lost credential, issue a new join token for the same node,
update the worker's Secret and restart the Deployment.

For direct access, retrieve the local sign-in token in a private terminal
and keep the port forward running. Open <http://127.0.0.1:7350>.

```sh
kubectl -n "$ns" get secret cxz-manager -o go-template='{{index .data "web-token" | base64decode}}{{"\n"}}'
kubectl -n "$ns" port-forward svc/cxz-web 7350
```

### Customize the installation

The commands above follow `main` and the `edge` image. For repeatable
deployments pin the manifest revision and [the image](#updates) separately.
For v0.2.0, save the following as `kustomization.yaml` in an empty directory
and run `kubectl -n "$ns" apply -k .` there after preparing the Secrets.
Use `standalone` in place of `worker` for direct access.

```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - https://github.com/lesomnus/cxz//deploy/kubernetes/worker?ref=v0.2.0&submodules=false
images:
  - name: ghcr.io/lesomnus/cxz
    newTag: v0.2.0
```

From a checkout, use `kubectl -n "$ns" apply -k deploy/kubernetes/worker`
or add an overlay under [`deploy/kubernetes/examples`](../deploy/kubernetes/examples).
To use your own configuration repository, replace the relative directory
references with Git URLs like the ones above, pinned to the same revision.

| Directory under `deploy/kubernetes/` | Use |
|---|---|
| `base/` | Manager, web gateway, collector, RBAC, manager volume and ClusterIP Services. Supply a usage database. |
| `components/clickhouse/` | Run the local ClickHouse service and its PVC. |
| `components/attach/` | Dial a hub using the worker's `cxz-hub` Secret. |
| `components/relay/` | Enable the optional [TUI relay](#using-it) and its NodePort. |
| `components/ingress/`, `components/tls/` | Configure [direct HTTPS access](#using-it): one of the two, with or without `components/attach`. |
| [`examples/alice/`](../deploy/kubernetes/examples/alice/kustomization.yaml) | Direct HTTPS, relay, shared database, Git credentials and a build service. Replace every placeholder. |

For example, save this as `deploy/kubernetes/examples/mine/kustomization.yaml`
before the first install. Choose a StorageClass available in your cluster.
This sets the class for both bundled claims. Set project storage separately
in [settings](#settings). Apply the directory with
`kubectl -n "$ns" apply -k deploy/kubernetes/examples/mine`.

```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - ../../worker
patches:
  - target: {kind: PersistentVolumeClaim}
    patch: |
      - {op: add, path: /spec/storageClassName, value: fast}
  - target: {kind: ConfigMap, name: cxz-kubernetes}
    patch: |
      - op: replace
        path: /data/settings.json
        value: |
          {
            "image": "mcr.microsoft.com/devcontainers/base:ubuntu",
            "user": "vscode",
            "storage": "40Gi",
            "storage_class": "fast",
            "requests": {"cpu": "1", "memory": "2Gi"},
            "limits": {"memory": "8Gi"}
          }
```

### Namespace access

The manager uses a single replica and `Recreate` because its SQLite databases
have one writer. Its ServiceAccount can manage pods, claims and Secrets in
this namespace, [resize](#changing-a-projects-cpu-and-memory) pods that run, read
PodTemplates, use pod exec and logs, and record Events.

A release may need more than its predecessor's Role allows, as resizing does
(`patch` on `pods/resize`). Changing only the image tag does not change the Role:
apply the installation's manifests of the same version with it.

Every pod, volume and secret an installation creates carries its `cxz.owner`
and `cxz.project` labels, and a manager acts only on objects whose labels are
its own. Between a manager and its projects every request is authenticated --
the project token, the broker's capabilities, signed telemetry -- so
installations sharing a cluster cannot reach into each other. A cluster with
many installations should still bound each namespace with a ResourceQuota and
a LimitRange, and keep namespaces apart with NetworkPolicy.

Codex accounts keep their default, brokered login: the manager holds the
central login and hands each project short-lived access tokens. On Docker the
broker is a Unix socket on the shared tools volume; a pod shares no volume, so
the manager also serves it at `CXZ_BROKER_LISTEN` and issues grants naming
`CXZ_BROKER_ADDRESS` (`tcp://cxz-broker:7351`). Every request carries the
capability issued for that project and account, as on the socket; the Service
is not published on any node.

The [token of a Claude account](accounts.md#claude-one-token-for-the-account) goes the
same way. It is not short-lived: it is good for a year, and like all that the broker
answers it crosses the cluster network without TLS. Where you do not trust that network,
register the account with a login for each session.

### The usage database

To share an existing ClickHouse server, give each installation its own
database and account. Have the server administrator create both, using a
unique random password of at least 16 characters.

```sql
CREATE DATABASE cxz_alice;
CREATE USER cxz_alice IDENTIFIED BY 'REPLACE_WITH_A_RANDOM_PASSWORD';
GRANT SELECT, INSERT, ALTER, CREATE TABLE ON cxz_alice.* TO cxz_alice;
```

1. [Prepare the namespace](#prepare-the-namespace) and the worker's hub
   Secret as above. Skip the bundled deployment commands.
2. Copy [the external ClickHouse overlay](../deploy/kubernetes/examples/external-clickhouse/kustomization.yaml)
   to `deploy/kubernetes/examples/mine/kustomization.yaml` in a checkout.
   Set the endpoints, database and user. For standalone use, remove the
   `components` block. For a private hub CA, append the web patch from
   [the CA example](../deploy/kubernetes/examples/private-ca/kustomization.yaml)
   to the existing `patches` list.
3. Provide the password as `cxz-clickhouse` key `password` in this namespace.
   Change the example's `secretKeyRef` to use a Secret you already manage.
   The following commands use a file containing only the password, without
   a trailing newline.

```sh
kubectl -n "$ns" create secret generic cxz-clickhouse --from-file=password=/path/to/password
kubectl kustomize deploy/kubernetes/examples/mine
kubectl -n "$ns" apply -k deploy/kubernetes/examples/mine
kubectl -n "$ns" rollout status deploy/cxz-manager
```

The example uses `base` and omits `components/clickhouse`, so it creates
no database pod, Service or PVC. The manager creates its tables. The
`cxz-telemetry` ConfigMap supplies the connection settings.

| Key | Value |
|---|---|
| `CXZ_TELEMETRY_DB_HTTP` | HTTP endpoint for queries and schema creation, e.g. `https://clickhouse.monitoring.svc:8443` |
| `CXZ_TELEMETRY_DB_NATIVE` | Native endpoint for the collector, e.g. `tcp://clickhouse.monitoring.svc:9440?secure=true` |
| `CXZ_TELEMETRY_DB_USER`, `CXZ_TELEMETRY_DB_NAME` | Account and database, defaulting to `cxz` and `telemetry` |
| `CXZ_TELEMETRY_DB_HOST` | Alternative to both endpoints for plaintext on ports 8123 and 9000, e.g. `clickhouse.monitoring.svc` |

For example, on a trusted network replace the overlay's entire `literals`
list with the following to use the default ports. Keep `behavior: replace`.

```yaml
    literals:
      - CXZ_TELEMETRY_DB_HOST=clickhouse.monitoring.svc
      - CXZ_TELEMETRY_DB_USER=cxz_alice
      - CXZ_TELEMETRY_DB_NAME=cxz_alice
```

Reapply the overlay after editing it. The generated ConfigMap name changes
with the connection and rolls the manager and collector together. After a
password-only change, run `kubectl -n "$ns" rollout restart deploy/cxz-manager`.
Check both `manager` and `collector` logs for connection errors. A new
database starts with its own usage history. Changing the connection does
not copy the old rows. Plain `kubectl apply` leaves previously deployed
database resources in place. Keep the old volume until you have verified
the new database and backed up any history you need.

Keep the bundled `cxz-otelcol` sidecar even if the cluster already has a
collector. Its `cxzidentity` processor [verifies project usage](#usage-telemetry)
against the manager's private registry. A stock OTLP endpoint cannot do that.

## Settings

The `cxz-kubernetes` ConfigMap is how projects run:

```json
{
  "image": "mcr.microsoft.com/devcontainers/base:ubuntu",
  "user": "vscode",
  "storage": "20Gi",
  "storage_class": "",
  "requests": {"cpu": "500m", "memory": "1Gi"},
  "limits": {"memory": "4Gi"},
  "image_pull_policy": "IfNotPresent",
  "ready_timeout": "10m",
  "runtime_rollout": "idle",
  "idle_stop": "never"
}
```

- `image` is the project container's image when a project names none. It must
  contain `/etc/passwd` with `user`, and `sh` for terminals.
- `user` runs the project runtime, every session and every terminal. Empty runs
  them as the image's user; Claude refuses to bypass permissions as root, so a
  non-root user is the useful default.
- `storage` and `storage_class` size the project's volume. Empty class is the
  cluster's default.
- `runtime_rollout` is what happens to project pods after the manager is
  updated: `idle` replaces them once their sessions are idle, `manual` only
  reports them. It does not hold back a replacement that a person asked for to
  [change CPU and memory](#changing-a-projects-cpu-and-memory). See [Updates](#updates).
- `idle_stop` is how long a project may do nothing before its pod is removed
  until it is used again, such as `30m`; at least `1m`. Empty or `never`, the
  default, keeps pods. See [Idle projects](#idle-projects).
- `requests` are what the scheduler places by; `limits` are the most a project
  may use. Give requests for the usual load and limits for the peak. See
  [Resources](#resources).

Restart the manager after changing it (`kubectl rollout restart
deploy/cxz-manager`); projects take it on their next start. A project that runs
with the previous `requests` or `limits` keeps them until then or until somebody
applies them, and [says so](#changing-a-projects-cpu-and-memory).

A project may override `image`, `user`, `storage`, `requests`, `limits` and
`idle_stop`, and add [pod templates](#pod-templates), when it is added. In the web dialog, edit
these settings in the form or switch to the schema-aware YAML editor. The CLI
accepts YAML, JSON, or an image reference.

Afterwards only [CPU and memory](#changing-a-projects-cpu-and-memory) and, by
[building](#building-images), the image can be changed. Other settings sent for a
project that is there already, by adding or starting it again, are refused
rather than ignored; the same ones may be sent again.

```sh
cxz project add --name 'Web' --alias web --config 'image: node:24
limits:
  memory: 8Gi'
cxz project add --name 'API' --alias api --config golang:1.27
```

Each new project mounts its own volume at `/workspace`. The container, agent
sessions and terminals start there. Use a project alias or UUID to select a
project, since this path is shared by every project. The API reports the
container path in `status.remote_workspace`. Existing projects keep the
workspace path saved with their sessions.

### Resources

`requests` and `limits` are maps from a resource to a Kubernetes quantity, such
as `{"cpu": "500m", "memory": "2Gi"}`. Values are strings: quote whole numbers.

| Written | Means |
|---|---|
| a project without `requests` (or `limits`), or with an empty map | the installation's map, whole |
| a project with `requests` (or `limits`) | that map **instead of** the installation's, not merged with it: with `{"cpu": "500m", "memory": "1Gi"}` in the settings, a project's `requests: {cpu: "2"}` has no memory request. The two maps are independent, so its limits are still the installation's |
| a resource in neither | not set on the container. cxz has no default of its own; Kubernetes takes a missing request from the limit, and a LimitRange in the namespace may fill either |
| `"0"` | passed on as written. A request of 0 reserves nothing. A limit of 0 is less than any other request, so it is refused beside one; it is not the way to write "no limit" |
| no limit | leave the resource out of `limits`. There is no word for it: `unlimited` is not a quantity. As an empty map inherits, a project cannot drop every limit an installation sets, only name others |

A value that is not a quantity, a negative one, and a request above the limit
for the same resource are refused when the project is added, with the values it
inherits counted: a project limit below the installation's request has to come
with a request of its own. In the installation's settings the same mistakes
keep the manager from starting. The pod is checked again when it is created,
after its [pod templates](#pod-templates), because the settings may have
changed since.

cxz sets no ceiling of its own: whoever may change a project may ask for any
amount. What a namespace may use is the cluster's to say, with a ResourceQuota
for all its pods and a LimitRange for each. A pod that they refuse is not made,
and the start fails with what the API server answered. cxz does not read either,
so the check above does not know them.

A project's pod has two short init containers without resources of their own, and
a ResourceQuota on requests or limits refuses a pod with a container that names
none. Give such a namespace a LimitRange with defaults.

These settings are for Kubernetes only: a Docker installation ignores them. A
Docker project's limits are whatever its devcontainer configuration gives the
container, through `runArgs` or its Compose service, and there `--config` is
the path of that configuration.

### Changing a project's CPU and memory

The `cpu` and `memory` of a project's `requests` and `limits` can be changed at
any time, on its page in the browser or with the CLI:

```sh
cxz project resources web                               # show
cxz project resources --requests cpu=2,memory=4Gi web   # the project's own
cxz project resources --limits memory=8Gi web           # a cpu limit stays as it is
cxz project resources --limits cpu= web                 # no cpu limit
cxz project resources --requests inherit web            # the installation's again
```

The change is saved for every pod the project gets later, and the pod that runs
now is given the values in place, without a restart, where Kubernetes can do
that. Where it cannot, the pod keeps what it has and cxz says why; it never
replaces a pod for this unless [somebody asks](#replacing-the-pod). A stopped or
sleeping project is not started. While the manager is starting
the project or fetching its agent's CLI, a change waits a few seconds and is then
refused; stopping the project ends a start.

What is shown, for requests and limits each:

| | |
|---|---|
| project | the project's own values, or that it inherits the installation's |
| installation | the installation's values |
| next pod | what a pod made now would get, and what decides each: the project, the installation, a [pod template](#pod-templates), which is merged last and so wins, or the limit, from which Kubernetes takes a request that nobody set |
| running | what the pod has: what its node reports, or what the pod asks for where the node (before Kubernetes 1.33) reports nothing. What a LimitRange filled in is marked and is not a difference |

and one of these states. It is read off the pod each time, so it is right after the
manager restarted and when somebody else changed the pod. In JSON it is `state`,
and what Kubernetes or the node said about it is `detail`.

| State | Means | What to do |
|---|---|---|
| `in_step` | the pod has what the next one would get | |
| `no_pod` | the project is stopped, asleep or was never started | |
| `in_progress` | the pod asks for the values and its node has not given them yet, usually for a second or two | wait |
| `waiting_for_room` | the pod asks for them, and its node has no room now. The node gives them once there is room. Until then the scheduler counts what the pod asks for as used, which can keep other pods off that node | wait, ask for less, or replace the pod, which may go to another node |
| `below_use` | the new memory limit is less than the project uses, so the node keeps the old one and tries again | stop what uses it, raise the limit, or replace the pod |
| `impossible_on_node` | the pod's node is too small for them | ask for less, or replace the pod |
| `refused` | a ResourceQuota, a LimitRange or another policy does not allow them, for a new pod neither | ask for less, or have the policy changed |
| `no_permission` | the manager's Role lacks `patch` on `pods/resize` | [apply the manifests](#namespace-access) of this version |
| `cluster_too_old` | the cluster cannot change a pod that runs | update it to 1.33 or later, or replace the pod |
| `needs_new_pod` | Kubernetes does not change this in a pod that runs; see below | replace the pod |
| `differs` | the pod has other values and could be given these, but nobody asked for that; or it could not be asked, and `detail` says why | apply them |
| `unknown` | the pod or a pod template could not be read, or no pod can be made from the settings; the problem is shown | |

That Kubernetes accepted a change is not that the pod has it, so `in_step` is
only said once the pod's node reports the values.

**What needs a new pod:** taking a request or limit away, rather than changing
it; anything that changes the pod's QoS class, such as the first request of a pod
that has none; another resource than CPU and memory, such as a GPU of a
changed installation or template; and a resource for which a pod template sets
the `resizePolicy` `RestartContainer`, since a restart ends the sessions.

**Differences nobody made here.** When the installation's settings or a pod
template change, or somebody changes the pod with kubectl, the project shows
`differs` and cxz does nothing about it. Apply it with

```sh
cxz project resources --apply in-place web
```

or **Apply to the running pod** in the browser. Only CPU, memory and the other
resources of the runtime container count for these states. That a pod has an
older image or template is not shown here, and a resize does not change it.

**Trying again.** A node that has no room yet tries again by itself. What the
API server refused is sent again by cxz, after a minute at first and at most
every half hour, until it is accepted, the values are changed or it is
cancelled. An accepted change that is cancelled stays with the pod: to take it
back, change the values back.

#### Replacing the pod

```sh
cxz project resources --apply when-idle web   # in place if it can be, else a new pod once idle
cxz project resources --apply now web         # a new pod now; interrupts what runs
cxz project resources --apply cancel web      # stop trying
```

`when-idle` waits until the project is idle in the sense of
[Idle projects](#idle-projects), with nobody using a terminal, and is dropped when
the pod gets the values in another way. cxz looks once a minute and replaces at
most one pod each time. This happens with `"runtime_rollout": "manual"` too: that
setting is about replacements nobody asked for. Values that the cluster refuses
would be refused for a new pod as well, so a project in `refused` keeps its pod.

The volume stays, and with it the workspace and the conversations. Sessions that
were running are resumed, without sending any message again; a session somebody
stopped stays stopped. A session that could not be resumed is named on the
project with the reason, in its error, until it is resumed. If no pod starts with
the new values within `ready_timeout`, the project gets a pod with those it had
before, and says so; `cxz project stop` ends the wait. A volume of a node-local
storage class keeps the project on its node, where a new pod finds no more room
than the old one did.

Replacing leaves an Event, `ResourcesReplaced`; others are `ResourcesApplied`,
`ResourcesNotApplied` and `SessionNotResumed`.

#### What can be changed, and by whom

A change is checked as when a project is added, and as the pod with its templates
would be; a refusal says where each of the two values comes from. Only `cpu` and
`memory` can be named. Any other resource that a project has, such as a GPU, is
kept as it is: a project that gets its first own `limits` starts with the other
resources of the installation's, and one whose own map has others that the
installation's does not cannot go back to inheriting that map, since they would
be lost. Neither the image nor a pod template can be changed this way, so a
change never needs the [trust](security.md#what-the-trust-check-sees) question.

Whoever may start or rename a project may change this: a browser's session, and
an [access token](roster.md) whose grant has `ProjectService/SetResources`,
which includes replacing the pod and thereby interrupting its sessions. A
change is recorded as an Event, `ResourcesChanged`, in the project's namespace.

### Devcontainer settings

`--config` and the settings editor take the settings above and nothing else. A
`devcontainer.json`'s contents are refused at `project add` or start when they
ask for something a pod does not have, naming each property and what to do
instead:

| Property | Instead |
|---|---|
| `build` other than `dockerfile` and `context`, `dockerFile`, `context`, `features` | build an image with them, push it and name it with `image` |
| `dockerComposeFile`, `service`, `runServices` | name one image; run other services in the cluster |
| `initializeCommand`, `onCreateCommand`, `updateContentCommand`, `postCreateCommand`, `postStartCommand`, `postAttachCommand` | do the work in the image, or from a session |
| `runArgs`, `privileged`, `capAdd`, `securityOpt`, `init`, `overrideCommand`, `appPort`, `workspaceMount`, `workspaceFolder` | remove it |
| `mounts` | keep what the project needs in the workspace or the image |
| `hostRequirements` | `requests` and `limits` |
| `remoteUser`, `containerUser` | `user` |
| `containerEnv`, `remoteEnv` | `env` on the runtime container, with `pod_template` |

Any other unknown setting is refused by name. So is a file's path where an image
belongs, such as `.devcontainer/devcontainer.json`: the manager does not read
the file. `build` with only `dockerfile` and `context` is cxz's own setting, what
[`cxz project build`](#building-images) builds from; it does not build on start.

The shared [Docker engine](docker.md) is refused as well: `cxz docker` says it
is not available. Saving it as `off` is accepted.

## Pod templates

What cxz has no setting for -- a credential from a Secret, a node selector, a
GPU, a sidecar, a CA bundle -- is added to project pods with the cluster's own
`PodTemplate`. cxz merges them over the pod it builds, in order:

1. the settings' `pod_templates`, for every project;
2. the project's `pod_templates`;
3. the project's inline `pod_template`, a template without a resource.

```json
{"pod_templates": ["git"]}
```

```sh
cxz project add --name 'ML' --alias ml --config '{"pod_templates": ["gpu"], "pod_template": {"spec": {"containers": [{"name": "runtime", "env": [{"name": "NODE_ENV", "value": "test"}]}]}}}'
```

A template's `runtime` container is merged into the project's own container;
any other name is a sidecar. The API requires an `image` on every container of a
PodTemplate: on `runtime` it is ignored -- the project's image comes from its
settings and builds -- so write anything, such as `"-"`.

Merging follows kubectl's strategic merge: `containers`, `initContainers`,
`volumes`, `env` and `imagePullSecrets` merge by `name`, `volumeMounts` by
`mountPath`, `ports` by `containerPort`; `tolerations`, `envFrom` and
`topologySpreadConstraints` are appended, so templates compose; maps merge and
other values replace.

A template may not change what cxz runs the project with, and a start that
would is refused, naming the template: the runtime container's command, args,
image, working directory, ports, probes and lifecycle; its environment and
mounts from cxz and anything under `/cxz`; the `tools` and `prepare` init
containers; cxz's volumes; `cxz.*` labels; `restartPolicy` and
`shareProcessNamespace`. The runtime starts as root and drops to the project's
user itself, so leave `runAsUser` and `runAsNonRoot` alone.

An inline `pod_template` comes with the project, so one that reaches the node or
the namespace -- `hostPath`, `hostNetwork`, `privileged`, capabilities, a Secret,
another claim, a service account -- is started only after somebody has trusted it,
as for a [devcontainer](security.md#what-the-trust-check-sees). `PodTemplate`
resources are the cluster's and are not asked about. This does not replace the
namespace's Pod Security level.

Images are not part of the question. The `devcontainer.metadata` label that is
[judged for a devcontainer](security.md#what-the-trust-check-sees) does nothing
in a pod, so cxz neither reads it nor asks about it.

Templates are read when a project's pod is created: a change applies on the
project's next start, and a missing one fails it. The manager reads
PodTemplates (its Role allows `get` and `list`); who writes them is the
installation's choice. The built-in `admin` and `edit` roles do not include
`podtemplates`, so grant it to whoever should, or keep them in gitops.

### Git credentials

Docker installations copy the host's GitHub login into projects. On Kubernetes
the credential is the person's own Secret, mounted with a template:

```yaml
apiVersion: v1
kind: PodTemplate
metadata: {name: git}
template:
  spec:
    containers:
      - name: runtime
        image: "-"   # required by the API; ignored
        env:
          # The token, for gh and for git through the helper below.
          - name: GH_TOKEN
            valueFrom: {secretKeyRef: {name: alice-github, key: token}}
          # git's configuration from the environment: a helper that answers
          # with the token for github.com. Nothing is written to the home.
          - {name: GIT_CONFIG_COUNT, value: "1"}
          - {name: GIT_CONFIG_KEY_0, value: credential.https://github.com.helper}
          - name: GIT_CONFIG_VALUE_0
            value: '!f() { test "$1" = get && echo username=x-access-token && echo "password=$GH_TOKEN"; }; f'
```

A file works the same way, from a Secret volume:

```yaml
        volumeMounts: [{name: gh, mountPath: /home/vscode/.config/gh, readOnly: true}]
    volumes: [{name: gh, secret: {secretName: alice-gh}}]   # its key: hosts.yml
```

Secret files are root's, mode 0644 by default: readable by the project user,
which suits a token. Prefer an HTTPS token to an SSH key, which `ssh` refuses
when others can read it. A Secret's contents are the installation's to manage
(an ExternalSecret, a SealedSecret); cxz only names it.

## Using it

**Command line.** Most commands talk to the manager they run beside, so run
them in the manager's container:

```sh
alias kcxz='kubectl -n "$ns" exec -it deploy/cxz-manager -c manager -- cxz --state /var/lib/cxz'
kcxz project add --name Demo --alias demo
kcxz project start demo
kcxz project exec demo -- git clone https://github.com/you/repo .
kcxz account add claude work
```

**TUI.** To allow direct TCP access, add [`components/relay`](../deploy/kubernetes/components/relay/kustomization.yaml)
to your overlay and a separate random `token` key to `cxz-manager`. The relay
opens TCP 30749 on every node. Choose a unique `nodePort` for each relay on
the cluster. Keep a local copy of the token in a private file.

```sh
cxz --endpoint tcp://NODE:30749 --token-file token                 # the sessions
cxz --endpoint tcp://NODE:30749 --token-file token chat SESSION
```

The relay is plaintext with a token: use it on a network you trust, or put it
behind a tunnel. Project terminals are not opened for remote callers, as in
Docker.

**Browser.** The gateway serves a loopback origin, which a browser treats as
secure without a certificate:

```sh
kubectl -n "$ns" port-forward svc/cxz-web 7350
# open http://127.0.0.1:7350 and sign in with web-token
```

For a reachable HTTPS address, give each installation a DNS name -- a record
per installation in the same gitops change that adds it, or one wildcard
`*.cxz.example` pointing at the ingress controller -- and add one of two
components to the overlay:

```yaml
components:
  - ../../components/ingress   # or ../../components/tls
```

| Component | Who terminates TLS | The gateway |
| --- | --- | --- |
| `ingress` | the Ingress, with the Secret `cxz-web-tls` | plain HTTP on the pod network, `--tls-proxy` |
| `tls` | the gateway, with the Secret `cxz-web-tls` mounted | `--tls-cert`, `--tls-key`; route it with TLS passthrough or a LoadBalancer Service |

Both set `CXZ_WEB_ORIGIN` on the `web` container to `https://cxz.example`, and
`ingress` sets the Ingress host to the same name: patch all of them to the
installation's name, as [`examples/alice`](../deploy/kubernetes/examples/alice/kustomization.yaml)
does. A wildcard certificate serves every installation from one Secret.

Either one also goes on a `worker`, or beside `components/attach` in any order:
the node stays attached to its hub and has an address of its own.

Each component appends its flags to the `web` container's `args`. An overlay
that patches `args` itself replaces the whole list, so those flags are lost
unless it repeats them. An overlay written that way to set the origin should
patch `CXZ_WEB_ORIGIN` under `env` instead.

`--tls-proxy` trusts the proxy for encryption only. Sign-in, the exact
`Origin` and the `Host` check are still the gateway's, so the Ingress must pass
the browser's `Host` through, as every common controller does by default. It
also means the hop from the controller to the pod is plaintext on the pod
network: choose `tls` when that network is not trusted.

### Several people on one gateway

The [hub deployment](../deploy/kubernetes/hub) runs a single gateway with
persistent storage and a Service. It runs without root, has no Manager or
Kubernetes API credentials and starts no projects. The base uses local owner
login. The [example overlay](../deploy/kubernetes/examples/hub/kustomization.yaml)
uses a single roster tenant and leaves owner login disabled.

1. [Install the cxz app and register its clients](roster.md) for the public
   origin. For the overlay as written, the browser callback is
   `https://cxz.example/auth/oidc/callback`. Bind the intended holders in roster.
2. Copy the example into a sibling directory under `deploy/kubernetes/examples`
   so `../../hub` still resolves. In `kustomization.yaml`, set the namespace,
   image, `CXZ_HUB_ORIGIN` and Service type. Match the namespace in
   `namespace.yaml`. Preserve the browser's host and any nonstandard port.
   The base Service is ClusterIP and the overlay uses a LoadBalancer. Route
   TLS through to the hub. To terminate TLS upstream instead, configure
   [`--tls-proxy`](web.md#reaching-it-from-another-machine) and a protected hop to the pod.
3. Edit [identity.json](../deploy/kubernetes/examples/hub/identity.json)
   for the issuer, tenant, app, gRPC address, account app and CLI registration.
   This file contains the `identity` object alone. Paths are inside the pod.
   Use a fresh directory under `/var/lib/cxz-hub` on the first deployment.
   The hub refuses an incompatible schema.
4. Provision the two Secrets outside the overlay. The hub mounts `cxz-hub`
   read-only at `/etc/cxz-hub/secret`. Include a random `web-token` even with
   `token_login` off. Keep the OIDC client secret and roster deployment key
   in separate files. For private CAs, add their PEM files to the same Secret
   and set `oidc.ca_file` or `roster.ca_file` to their mounted paths. The pod
   must reach the issuer, account app and roster's gRPC listener.

For a copy named `team-hub` and the example namespace, run these commands from
the repository root. Set `credentials` to the private directory outside the
checkout containing the five files.

```sh
credentials=/run/secrets/cxz
kubectl create namespace cxz-hub
kubectl -n cxz-hub create secret tls cxz-hub-tls \
  --cert="$credentials/tls.crt" --key="$credentials/tls.key"
kubectl -n cxz-hub create secret generic cxz-hub \
  --from-file="$credentials/web-token" \
  --from-file="$credentials/oidc-client-secret" \
  --from-file="$credentials/roster-key"
kubectl apply -k deploy/kubernetes/examples/team-hub
kubectl -n cxz-hub rollout status deployment/cxz-hub
```

Keep one replica. SQLite and the outbound connections from nodes belong to one
process. A changed identity ConfigMap restarts the hub. After rotating a Secret,
restart the Deployment to reread it. People sign in again and nodes reconnect.
Take consistent backups of the `cxz-hub` volume, including SQLite's write-ahead
log. Losing node registrations requires joining again.

[Attach a worker](#worker-connected-to-a-hub) in a separate namespace.
Update that installation through its Deployment.

## Building images

cxz does not run an image builder or a registry, but it uses yours. Name both
in the settings and a project can be built from its own workspace:

```json
"build": {
  "buildkit": "tcp://buildkitd.build.svc:1234",
  "registry": "registry.example.com/cxz",
  "auth_secret": "cxz-registry"
}
```

- `buildkit` is a BuildKit daemon's address, as `buildctl --addr` takes it.
- `registry` is where images are pushed. New projects use `REGISTRY/PROJECT_UUID`.
  Existing projects keep their name-based repository.
- `pull_registry` is how the nodes name that registry, when it differs from how
  the builder reaches it — for example a registry the builder reaches as
  `registry:5000` and the nodes pull as `localhost:30500`. Empty is `registry`.
- `auth_secret`, optional, is a `kubernetes.io/dockerconfigjson` Secret: builds
  push with it and project pods pull with it.
- `insecure` pushes over plain HTTP.

```sh
kcxz project build --dockerfile .devcontainer/Dockerfile --context . demo
kcxz project build demo        # again, with what it last built with
```

The build runs in the project's pod, where the workspace is, with the
`buildctl` the pod copies from the manager's image. It pushes
`REGISTRY/NAME:TIMESTAMP`, and the project is restarted on that image **by
digest**, so what runs is what was built whatever the tag points to later. The
volume, and with it the workspace, sessions and tools, is kept. The output of
the last build is the project's `build.log` in the manager's state.

The image still needs `/etc/passwd` with the project user and `sh`. Builds are
asked for, never automatic. The browser UI has no build action yet.

## Usage telemetry

Usage comes from [managed telemetry](managed-telemetry.md) here as on Docker,
with the same schema. The server can be bundled or [shared](#the-usage-database).
The collector runs beside the manager. The manager configures and checks both.
It writes the collector configuration and per-project ingest registries to
its own volume, which the collector reads, and creates the schema once the
database answers.

A project pod cannot reach the collector's socket, so its runtime makes that
socket itself and forwards each connection to `CXZ_TELEMETRY_COLLECTOR`
(`tcp://cxz-telemetry:4317`). Agents and the supervisor send exactly what they
send on Docker, signed with the project's credential; the collector rejects
anything that does not verify against its registry. The collector's Service is
not published on any node.

## A project's pod

| Path | From |
|---|---|
| `/workspace` | the project volume, `workspace/` |
| `/cxz/state` | the project volume, `state/` — the runtime's databases, sessions, logins |
| `/cxz/tools` | the project volume, `tools/` — cxz and the agent CLIs |
| `/cxz/secrets` | an in-memory emptyDir |

Two init containers run before the runtime: one copies cxz from the manager's
image into `tools/`, the other — in the project's image, as root — copies the
runtime manifest from the project's Secret and gives `state/`, `tools/` and
`workspace/` to the project user. The runtime then starts as the container's
command, run as that user by cxz itself, and the pod is ready when it answers on
port 7348. `shareProcessNamespace` makes the pause container PID 1, which reaps
what agents leave behind.

The workspace starts empty. Clone into it from a terminal or a session.

| Operation | What happens |
|---|---|
| start | Create the volume claim, secret and pod if missing; wait until the runtime answers |
| stop | Delete the pod; keep the volume. The project is `stopped` |
| remove | The same, and the project is `absent`, as before its first start |
| erase | Delete the pod, the volume claim and the secret |

A start that fails says why, with the last lines of the container that failed,
and deletes the pod, so that it does not hold the CPU and memory it asked for.
A pod whose runtime has run is kept, for its log. A project that no node has
room for waits for up to `ready_timeout` and shows the scheduler's reason
meanwhile; `cxz project stop` ends the wait.

Closing a terminal ends what runs in it, as closing an SSH connection does. Use
a session, or `nohup`, for work that should go on.

A volume claim is bound to the node its first pod ran on when the storage class
is node-local (`local-path`); the project comes back to that node. A network
storage class lets it move.

The first start of a project downloads its agent CLI into `tools/` in the
background; creating a session waits for it.

## Idle projects

With `idle_stop` set, a project that has done nothing for that long gives its CPU
and memory back to the cluster: cxz deletes its pod and keeps its volume. The
project is **asleep**: `asleep` in `cxz project ls`, and in JSON `state`
`stopped` with `provision_step` `asleep`. Using it starts it again.

It is off unless you set it, for the installation or for one project; `never`
keeps one project awake where the installation sets a time.

**What counts as idle** is what an [update](#updates) waits for: no turn, tool,
approval, waiting message or background process for five minutes. In addition
nobody may be using the pod directly. A command run with `cxz project exec`
counts until it ends. A terminal counts while something runs in it, or if it was
used in the last five minutes; one that is only left open does not. A process
that detached from its terminal, such as a server started with `nohup`, does
not count either: set `never` for a project that should serve. `idle_stop`
counts from there, so a project with a session running sleeps about five minutes
later than the setting says. The time starts over when the manager restarts.

**What wakes it:** sending a message or a file, resuming or creating
a session, opening a terminal, `cxz project exec`, `shell` and `start`. Reading
does not, because an open browser tab reads all the time; so a conversation the
browser has not loaded can only be read once the project is awake, and the browser
says so and offers to wake it. The sessions
that were running are resumed; one that could not be is named on the project. What wakes the project waits for that, and people
who arrive at the same time wait for the same start.

Using a project is not trusting it. One whose `pod_template` asks for something
that nobody has agreed to is not woken but refused with the question, and stays
asleep until a person starts it and says yes. What was agreed to before it slept
is not asked about again. Asking what a start would say (`ProjectService/Check`)
does not wake it either.

**How long it takes:** measured on k3s with `local-path` volumes on two Jetson
Orin nodes, about 6 seconds from sending a message until it was accepted, where
the image is on the node. An image that has to be pulled comes on top: a first
start took 21 seconds, 13 of them for `devcontainers/base:ubuntu`. A network
volume that has to be attached adds its own time, which was not measured, nor was
what a provider needs to load a long conversation again.

**What it does not do:** a project a person stopped stays stopped, whoever uses
it. On a node-local storage class the project returns to the node its volume is
on, and waits if that node has no room left. The volume itself is not given
back. A sleeping project's event is `ProjectAsleep` in `kubectl get events`.

## Updates

cxz does not update itself on Kubernetes. The manager's version is the image
tag of its Deployment, and changing it is the deployment's job: edit the tag
where the installation is declared and let the cluster roll it out.

```yaml
images:
  - name: ghcr.io/lesomnus/cxz
    newTag: sha-39c5834ac4ef9b1760ad9851ad2a91a4bd1e3676 # use the full SHA of a published build
```

`cxz self-update`, `cxz use`, `install`, `uninstall` and `purge` refuse to run
against a Kubernetes manager and say so. The manager's background checks for
new builds and agent CLI versions do not run either.

A project pod's runtime is the manager's image at the moment the pod was made:
the `tools` init container copies cxz out of it. After a manager update,
existing pods still run the previous runtime. cxz carries the new one down to
them the way a Deployment replaces its pods when its template changes. The
version is still the one a person declared.

- **When:** a pod is replaced once every session in it has been idle for five
  minutes (`CXZ_UPDATE_IDLE` in the project, as for Docker). The check runs
  under the runtime's maintenance lease, so no turn can start between the check
  and the replacement.
- **One at a time:** at most one pod is replaced per minute, so a manager update
  does not restart every project at once.
- **Terminals** open in the project are closed.
- **Sessions:** the workspace and conversations are on the project's volume.
  Sessions that were running before are resumed afterwards. A session someone
  stopped stays stopped. One that could not be resumed is named on the project,
  with the reason, until it is resumed. Agent CLIs are refreshed as on any start.
- **Busy projects:** a project with work in flight (a turn, a tool, a pending
  approval, input being typed) is asked again on the next pass.
- **Visible:** the pod is labelled `app.kubernetes.io/managed-by: cxz` and
  annotated with its runtime's `cxz.revision`. A replacement leaves an Event
  (`RuntimeReplaced`) on the pod, shown by `kubectl describe` and
  `kubectl get events`. Until it is replaced, the project reports
  `runtime_outdated` (`cxz project ls --format json`), and the web UI marks its
  state icon.

Set `"runtime_rollout": "manual"` in the settings to only report outdated pods.
A person then replaces them with `cxz project stop` and `cxz project start`, or
`kubectl delete pod`. The default is `"idle"`.

A pod is outdated when its `tools` image differs from the manager's own. That
image is compared by digest when the node reports one, and by reference
otherwise. A moving tag such as `edge` that is pulled again without a digest
looks unchanged, which is one more reason to pin `sha-` tags.

**Compatibility.** A manager talks to runtimes of other builds as long as they
share its protocol (`cxzupdate.Protocol`, recorded on the pod as
`cxz.protocol`), so an outdated pod keeps working until it is replaced. A
release that changes the protocol makes the manager replace older pods without
waiting for idle, because it cannot be relied on to talk to them. A pod made
before these annotations existed is taken to speak the current protocol.

## What does not work yet

- **No devcontainer.json.** An image is either prebuilt or
  [built](#building-images) from a Dockerfile; devcontainer features, Compose,
  lifecycle hooks and a Docker engine inside projects are not available, and
  [asking for one is refused](#devcontainer-settings).
- **Conversation history needs the project running.** The manager cannot read a
  pod's volume, so it asks the project's runtime; the history of a project that
  is stopped or asleep is not readable until it starts.
- **Auxiliary AI** (summaries, suggestions, titles) is off: it runs in containers
  of a Docker engine.
- GitHub credential sync and host git configuration are Docker's: mount your
  own with a [pod template](#git-credentials).
- The browser editor, file attachments, workspace downloads, and browsing
  an agent's own data or copying it between projects still use Docker and are not available.
- **Moving a session** to or from a Kubernetes project: `cxz session move`,
  `export` and `import` refuse it.
