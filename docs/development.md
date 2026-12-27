# Development

## User-visible changes

For a user-visible behavior change, update the stable feature ID in the
[feature specification](feature-spec.md) and the affected CLI/TUI/web cells in
the [support matrix](client-support.md) in the same PR. Link implementation
evidence and explain partial support or platform gaps; an open PR or a server
RPC does not count as an implemented client feature.

Update the [mobile web plan](plans/mobile-web.md) only when delivery scope,
sequencing or open design decisions change. Keep proposed priorities out of the
support matrix. Use the specification's shared contracts and the plan's mobile
acceptance scenarios when validating equivalent client operations.

## Building

```sh
git submodule update --init --recursive   # once per clone or worktree
CGO_ENABLED=0 go build -o cxz ./cmd/cxz
```

The submodule is `ts/packages/nox`, the web UI's component library. Go alone does
not need it. The UI and every [image build](#images) do: with the directory empty,
the build stops at copying `ts/packages/nox/package.json`.

Go 1.27. One binary is the CLI, the TUI, the manager and every in-container entry
point; which one it acts as depends on the subcommand.

`cxz manager serve` runs the server in the foreground against a local state
directory — the usual way to iterate on server code. `--agent /path/to/claude` points
it at a specific agent binary.

## Tests

For web UI edits against a real local Manager, run `cxz web up` on that host and
`npm run dev` in `ts/`. Vite reads the installed web settings and signs in using
the local token file. See [web development](web.md#developing-the-ui-against-the-installed-manager).

```sh
go vet ./...
go test ./...
CXZ_TEST_RACE=1 go test -race ./internal/... -count=1
go run ./tools/genproto
go tool pd gen --check .
```

Generated code is checked in. `genproto` and `pd gen --check` verify it still
matches the `proto/` definitions — run them when you touch a `.proto`.

Cross-compile the frontend before pushing; CI builds Windows:

```sh
GOOS=windows GOARCH=amd64 go build -o /dev/null ./cmd/cxz
GOOS=windows GOARCH=arm64 go build -o /dev/null ./cmd/cxz
```

Build `./cmd/cxz`, not `./...` — some packages are Linux-only by design and will
fail for Windows without that meaning anything.

### Live probes

```sh
node scripts/probes/owned-session-live.mjs CLIENT_STATE PROJECT codex ACCOUNT
```

Probes use a real, explicitly selected, disposable project and spend real provider
usage. They are not part of `go test`.

## Images

CI uses a two-stage Bake: `build` exports static amd64 and arm64 binaries, then
`app` packages them with `internal/installer/image.Dockerfile`. The same Dockerfile
is embedded in `cxz install`, so a local install and a released image are built the
same way.

```sh
# the build context is this checkout, submodule included
git submodule update --init --recursive

TAG=edge BUILD_HASH=$(git rev-parse HEAD) docker buildx bake build

# local smoke test, assuming an amd64 engine
TAG=local docker buildx bake app --set app.platform=linux/amd64 --load
docker run --rm ghcr.io/lesomnus/cxz:local version

# publish; needs registry credentials and both binaries prepared
TAG=edge BUILD_HASH=$(git rev-parse HEAD) docker buildx bake app --push
```

After tests pass, pushes to `main` publish `ghcr.io/lesomnus/cxz:edge` and
`ghcr.io/lesomnus/cxz:sha-COMMIT` for both platforms. Pull requests build without
registry login.

**`edge` moves.** Record a digest when you need an exact build.

`BUILD_HASH` is what `cxz version` reports as the revision, and what `cxz install`
builds the browser UI from when no built UI is at hand. A binary built without a
full, pushed commit hash there cannot install a local image; name one with
`--image`, or a built UI with `CXZ_WEB_ASSETS_DIR`.

The build context excludes workspace state and credentials. Tests run on the CI
runner, not inside the Docker build. `docker-bake.hcl` defines outputs, platforms,
tags and image metadata.

## Diagnostic recordings

`F9` or `/record` records what the TUI did. `/record status`
prints the path; the file is JSONL under the client state directory.

Recorded: decoded key categories, focus and cursor movement, window size, event
types, RPC status codes, and timings — update and render duration, transcript
rebuild cost and what it walked, window eviction, quota recomputation, history
requests.

Not recorded: typed or pasted text, conversation content, credentials, raw screen
output.

Up to 12,000 events are kept with a dropped count. A recording covers one run of
the TUI.

This is the tool for "the TUI feels slow" or "this key does nothing". A timing
without a recording is a guess.

## Codex response stalls

Response silence alone does not prove a stalled inference. Codex can pause between
commentary, reasoning and tool calls and still finish normally. The supervisor
therefore does not interrupt a turn for silence by default; the user can still
interrupt or stop it explicitly.

An installation can opt into a silence deadline by setting
`CXZ_CODEX_PROGRESS_TIMEOUT` to a positive Go duration, such as `5m`, in the project
runtime environment. Unset, zero, negative or invalid values disable this deadline.
Running native tools, compaction and human approval waits remain excluded, and
account/background telemetry does not reset the response timer. When the configured
deadline expires, the supervisor sends one `turn/interrupt`. A completed interrupt
returns the session to idle; rejection or missing completion after the grace period
stops the agent as a resumable failure. The journal and native thread ID are
retained, and user input and tool calls are never replayed.

The policy is loaded by a new supervisor. Updating the UI or sources does not change
an already running supervisor; update the project runtime and restart the session.

## Pinned versions

Claude 2.1.267, Codex 0.154.0, devcontainer CLI 0.89.0. The two agents' are what
an installation starts from: the manager looks for newer releases once a day, so
sessions usually run a later one. Codex integration follows
its generated schema and the official
[app-server protocol](https://learn.chatgpt.com/docs/app-server).

## Conventions

Commit subjects are capitalised and imperative, with no conventional-commit prefix.
The body says why, not what. Pull requests merge with `--rebase`, keeping history
linear.

There is no hand-written changelog: git history is the record of what changed, and
the pages in this directory are the reference for how things work.

## Not in scope

Web and IDE interfaces, roster authentication, dotfile and SSH forwarding, and
encrypted off-host backup are separate work. Large journals will eventually need
segmentation and indexing.

## Web client

The pinned payday Go module provides Connect/gRPC-Web serving. `ts/` contains
its generated TypeScript contracts and the React client, using payday
Store/Queries. To regenerate, build and test:

```sh
git submodule update --init --recursive
npm ci --prefix ts
go tool pd gen --ts .
npm run --prefix ts build
npm run --prefix ts test
cd ts
# The system libraries need root; the browser itself installs per user. Without
# the first line Chromium exits 127 with
# "libglib-2.0.so.0: cannot open shared object file", and every browser test
# fails in milliseconds for a reason that is not the test.
sudo npx playwright install-deps chromium
npx playwright install chromium
npm run test:browser
npm run test:browser:plaintext
npm run test:browser:hub
```

Commit `ts/gen/` after contract changes. `internal/webui/assets/` is the ignored
production browser build; it is served from disk, never embedded in Go. Go-only
builds require no browser bundle or Node toolchain. Docker/release builds compile
the UI with the locked npm dependencies and include it in the manager image at
`/usr/local/share/cxz/webui`. CI builds the UI and checks generated contract drift.

For a local gateway, build the UI first, then from the repository root run:

```sh
cxz web serve --assets-dir internal/webui/assets
```

Use the usual web configuration.
`CXZ_WEB_ASSETS_DIR` also selects a directory. Without an override, the gateway
looks for a `webui` directory beside its executable (or in the parent release
build directory), the installed image directory,
and then the repository build directory. It reports a missing build at startup.

Local `cxz install` copies a separate UI bundle into its build context and includes
its contents in the image cache key. If no bundle is available, a clean recorded
source revision lets Docker build the UI from the exact executable revision;
source self-updates therefore still need no host Node installation. An unversioned
or dirty development executable needs a local UI build or an explicit published
image. Never fetch a moving branch to supply UI for an already built executable.

Keep generated files untouched by formatting tools. `npm run --prefix ts format`
formats authored client source only.

Playwright launches an opt-in gateway fixture backed by in-memory gRPC services;
it does not start Docker or call a real agent. See
`internal/webui/browser_test.go` and `ts/e2e/`. `test:browser:plaintext` runs the
same fixture over loopback http, which is the desktop gateway's own transport:
what it checks is a browser rule rather than ours, that Chrome treats
`http://127.0.0.1` as a secure context and so keeps the `__Host-` session
cookie. `test:browser:hub` runs it as a hub of several people with token sign-in.
`CXZ_BROWSER=firefox` or `webkit` runs `test:browser` on that engine, which CI does
not; use it for what engines do differently, such as scrolling in
`late-settings.spec.ts`.
Ordinary `go test ./...` skips these fixtures. See [web.md](web.md) for
actual gateway usage.

## Browser-only design sandbox

`npm run --prefix ts sandbox` builds the Go/WASM fake backend and opens the shared
web UI without Docker or accounts. See [web design sandbox](web-sandbox.md) for
scenarios, reset/seed controls, static builds and test boundaries.
