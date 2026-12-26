# Client support matrix

Current implementation status for the stable IDs in [the feature specification](feature-spec.md).
Scheduling belongs in [the mobile web plan](plans/mobile-web.md), not this table.

Baseline audited against main `df35808` on 2026-10-03. This is source/documentation
coverage, not a claim that every combination has been exercised on every device.
Web support requires a user-facing implementation: an existing server RPC is not a web UI.
Open PRs remain pending until merged. In particular,
[#79](https://github.com/lesomnus/cxz/pull/79) is not counted as shipped here.

- **Supported**: the surface implements the stated capability, subject to noted
  provider, host or transport limits.
- **Partial**: only the listed subset is implemented; the missing portion is named.
- **Not implemented**: no corresponding user-facing implementation was found.
- **N/A**: the interaction does not apply to that client, not a claim of support.
- **Shared / External**: behavior comes from agent/server guidance or the OS,
  respectively, rather than a dedicated client feature.

CLI means a user-facing `cxz` subcommand. Internal entry points, raw RPC access,
and sending slash text to an agent are not dedicated CLI support. TUI means the
interactive `cxz` frontend, including slash commands. Linux host operations are
not automatically supported by the Windows frontend. A deliberate exclusion is
explained in the mobile plan; it remains Not implemented in the web column.

## Projects, sessions, and navigation

| ID | CLI | TUI | Web |
|---|---|---|---|
| NAV-01 | Supported: `project ls`, `session ls/get`; includes down/foreign projects; sessions by recent activity with project/status filters, who waits for an answer, every configured connection, and TSV for a picker; `session ls` on Windows too, for connections ([columns](cli.md#listing-sessions)) | Supported: project/session lists, active-project filtering, hover + creation shortcut and ? help | Partial: listed projects and sessions with pagination, identities/agent/state, current-session highlight, fixed panel heading and panel-hover scrollbar handle with pointer expansion; [web client](web.md) |
| NAV-02 | Partial: `chat` opens one session in the TUI, optionally at an event, on Windows and Linux, with the [draft](tui.md#unsent-drafts) left there ([source](../internal/tui/drafts.go)); no view history | Supported: session navigation and Alt+Left/Right history | Not implemented |
| SES-01 | Supported on Linux: `session new`, also [on another machine](cli.md#a-session-on-another-machine) with a new Claude session's login on the terminal ([source](../cmd/cxz/session_new_remote.go)); no logins through a hub; not in the Windows client | Supported: new-session account/login flow | Not implemented |
| SES-02 | Supported on Linux: `project add/set`, `session rename` ([source](../cmd/cxz/session_admin.go)), `ai title --text`; `project set` over any connection | Partial: session alias rename; no project metadata editor | Not implemented |
| SES-03 | Partial: `session interrupt/stop/resume`; restart requires explicit stop then resume | Supported: lifecycle controls, `/stop`, `/restart`, detach; pending resume indicator | Not implemented |
| SES-04 | Supported: `session erase --yes` | Supported: confirmed permanent erasure | Supported: confirmed single/bulk erasure; client-side stopped-session filtering |
| SES-05 | Partial: `session export/import` on Linux, over any connection; Kubernetes projects are not supported yet and the Windows client has only `session ls`; [source](../cmd/cxz/session_archive.go) | Not available | Not available: the fork dialog says another connection cannot be chosen yet |
| PRJ-01 | Supported: `project add/up/down/recreate/purge`; leaving a start does not cancel it, `project stop` does | Partial: provisioning through session creation; no complete project lifecycle menu | Not implemented |
| PRJ-02 | Supported: host configuration, `devcontainer render/docker-compose`; on Kubernetes, `project add --config` takes [project settings](kubernetes.md#devcontainer-settings) and refuses devcontainer ones; asks for [trust](security.md#what-the-trust-check-sees) inline or takes `--trust-config` ([check](../internal/workspace/host_access.go)); not over a hub with an access token | Partial: consumes provisioning configuration; no template editor/render command | Partial: starting a project, or recreating it for a changed configuration, lists what the configuration asks of the host, in English in every language, each marked with the kind of access, and asks to trust it ([client](../ts/src/pages/projects/trust-findings.tsx)); on Docker, the project page shows the effective files and merged Compose result with a note of what was left out, and changes the devcontainer file by recreating the container ([use](web.md#a-projects-devcontainer-configuration), [client](../ts/src/pages/projects/project-configuration-fields.tsx)); a file that is refused or not trusted leaves the container as it was; Compose override and default template [shown](web-settings.md#installation-files), changed only on the host or as [devcontainer defaults](web-settings.md#devcontainer-defaults); [which projects](web-settings.md#project-containers) use the template or need to be recreated ([client](../ts/src/features/settings/components/project-standings.tsx)); no Kubernetes project settings after creation |
| PRJ-03 | Partial: Kubernetes installations that set [`idle_stop`](kubernetes.md#idle-projects), off by default; `project ls` shows `asleep`, and `project exec/shell/start` and `session send/resume/new` wake it | Partial: shown as stopped; sending, resuming and creating a session wake it | Partial: the project list shows Asleep; sending, resuming, creating a session and opening a terminal wake it, with no sign of the wait beyond the pending request |

## Conversation, input, and files

| ID | CLI | TUI | Web |
|---|---|---|---|
| CHAT-01 | Supported: `chat` opens the TUI on the session; `session events` raw stream and `session get` for scripts | Supported: streamed transcript and state | Supported: recorded/live messages, tool-event details and session state; internal raw/polling/control records omitted from transcript without losing metadata or replay; successful completion is folded into the matching final response footer, with failure/interruption and unmatched notices retained; sparse-history prefetch and anchored paging/resize; [web client](web.md) |
| CHAT-02 | N/A: raw command output, no Markdown conversation UI | Supported: Markdown and copy controls | Not implemented |
| CHAT-03 | Partial: raw `session events`; no input/output inspection UI | Supported: `/view`, `/details`, tool preview tabs; `/details` says what a storage limit removed | Partial: grouped tool status rows with shell/script preview and input/output/result/approval records in the shared floating card, with a note for what a storage limit removed; file edits retain raw details rather than a normalized diff preview; [web client](web.md) |
| CHAT-04 | Partial: `chat --at SEQ`, `session events ID AFTER_SEQ`; navigation is the TUI's | Supported: history window and navigation controls | Supported: bounded cached history, virtualized rows, anchored paging, directional prefetch, follow-latest and pinned prompt navigation; [history transport](web-conversation-history.md) |
| CHAT-05 | Partial: recorded event telemetry; no dedicated session usage report command | Supported: turn metrics, `/usage` and quota display | Partial: composer account-quota graph with all reported windows in hover/focus and a context meter; usage reports in account, project and session details, and [over all connections](web.md#usage-of-all-connections) with partial totals marked |
| CHAT-06 | Not implemented: no dedicated context command | Supported: `/context`, Summary/Raw | Not implemented |
| CHAT-07 | Not implemented: no dedicated compact command | Supported: `/compact`, provider/idle constraints apply | Not implemented |
| CHAT-08 | Partial: session creation model and configuration defaults; no session catalog/effort command | Supported: `/model`, `/effort` where provider supports them | Partial: model at session creation, a per-agent default kept in the browser, composer model/effort menus with catalog time and refresh; no installation-wide default |
| CHAT-10 | Supported on Linux: `conversation search` over every project from the conversation index, substring/regex/fuzzy, windowed; absent from the Windows frontend's command set | Supported: Ctrl+F in a conversation with as-you-type matches and Enter to walk them; Ctrl+Shift+F (or Tab in the bar) for project and installation scope with a chosen-from result list | Not implemented |
| CHAT-09 | Not implemented: no dedicated background-task command | Supported: `/background` where reported | Not implemented |
| INPUT-01 | Partial: `session send` text argument; editing belongs to caller/shell | Supported: composer, selection, per-session drafts that outlive the TUI, line move/duplicate/indent, auto-indent, Undo/Redo, multi-click selection, cursor-preserving wheel scroll, logical-line gutter and Alt+W whitespace display | Not implemented |
| INPUT-02 | Supported: generated `--help` and completion for CLI actions | Supported: `/help` and slash hints | Not implemented |
| INPUT-03 | N/A: no composer/chips | Supported: `/paste`, Ctrl+P, text/file modes and expansion | Not implemented |
| INPUT-04 | N/A: no conversation composer | Supported: path hints and previews | Not implemented |
| FILE-01 | Not implemented: no user-facing attachment command | Supported: host-file references and upload chips | Not implemented |
| FILE-02 | Not implemented: no user-facing download command | Supported: `/download` and transfer progress/cancel | Not implemented |
| INPUT-05 | Not implemented: no user-facing redact command | Supported: `/@redact` on supported local/SSH transports; plaintext TCP refused | Not implemented |
| INPUT-06 | External: shell/terminal text input; no cxz STT | External: OS/terminal text input; Win+H observed working, no cxz STT | Not implemented |
| INPUT-07 | N/A: shell supplies text | Supported: `@` alias grid with filtering, keyboard/mouse selection and title preview | Not implemented |

## Approvals, questions, and authentication

| ID | CLI | TUI | Web |
|---|---|---|---|
| AUTH-01 | Supported: endpoint/named-connection flags, `connection ls/enroll/check/forget`, mutual-TLS connections and foreground SSH `connection tunnel` on Windows/Linux, `hub login/nodes/logout` and `hub://` nodes for chat, session, project list, search, AI, MCP and skill commands ([limits](cli.md#a-hub)); HTTPS identity remains unchanged | Supported: same connection routing and identity display; through a hub without terminals, logins, local file uploads and `/@redact` | Not implemented |
| AUTH-02 | Supported: account/backend/binding commands, all but `account login` over any connection, `account unpin`, `account retire` and `account restore`; provider/platform limits apply | Partial: Accounts and login workflows, no full backend/binding administration UI; no provider-account pin display; retired accounts are marked and cannot be chosen, but not retired or restored here | Partial: account page shows the provider-account pin and can unpin it; starting a session whose account lacks its central login names the account and links to that page; retired accounts are marked and cannot be chosen, but not retired or restored here, except on a hub of several people, where a person adds, edits, removes and restores the accounts the hub brings to their nodes, keeps one off a node, and sees each node's login state ([use](web.md#accounts-on-every-node), [client](../ts/src/features/hub/accounts-section.tsx)); no full backend/binding administration UI |
| APPROVAL-01 | Partial: `session get/events/reply`; raw inspection only | Partial: pending `/approval` and decisions; completed row inspection pending #79 | Not implemented |
| APPROVAL-02 | Partial: `session reply` structured JSON, no question UI | Supported: `/answer` structured questions | Not implemented |
| APPROVAL-03 | Not implemented: no dedicated permission-policy command | Supported: `/permission`, server-owned policy | Supported: session menu, per session, with confirmation for full control |
| APPROVAL-04 | Partial: raw request/reply flow, no dedicated elicitation UI | Partial: consent/form/URL handling; transcript identity/message fixes pending #79 | Not implemented |

## Memory, extensions, and auxiliary AI

| ID | CLI | TUI | Web |
|---|---|---|---|
| TASK-01 | Shared: built-in agent Task MCP; no task subcommands | Shared: agent Task MCP; no task board or commands | Supported: cached project table, List/changes-only Watch synchronization, details/editing, confirmed Release and owner/source links; fixed-width readonly title expansion/copy, top actions and paged retained Audit history; animated previous/next previews with owner/priority and stable empty boundaries; shared project/session filters and older-completion paging; agent Task MCP and WASM parity; [Task API](tasks.md), [synchronization](task-synchronization.md) |
| MEM-01 | No dedicated command | Supported: `/memory` document browsing/search | Supported: project documents, body/label search, grouped Markdown preview, inline title rename and panel actions; new-copy source editor |
| MEM-02 | No dedicated lifecycle command | Supported: document lifecycle and session seeded from a copy | Supported: create/copy with draft editing, inline rename, trash/restore/purge; version history/diff is not shown in the detail UI |
| MEM-03 | Not implemented: no dedicated native-memory browser | Supported: original agent file browser from memory view | Not implemented |
| MEM-04 | Shared: agent/MCP guidance, no compact command for shared memory | Shared: agent/MCP guidance, no separate compact UI | Not implemented |
| MEM-05 | Shared: built-in MCP tools; no dedicated CLI command | Shared: agent can invoke MCP tools; no dedicated transcript search view | Shared: agent can invoke MCP tools; no dedicated transcript search view |
| MCP-01 | Supported: `mcp list/add/remove/enable/disable/inherit` | Partial: Settings list/add/toggle/inherit; no removal action | Supported: Settings page with add/edit/remove, default and project activation/inheritance; stored values are kept by name and never read ([use](web.md#managing-mcp-servers), [client](../ts/src/features/mcp/mcp-settings.tsx)) |
| MCP-02 | Supported: `mcp logs/restart` | Not implemented: no dedicated MCP log/restart controls | Supported: each session's launched servers with state and pending changes, log and reconnect ([client](../ts/src/features/mcp/mcp-connections.tsx)); read on request, not followed |
| SKILL-01 | Supported: `skill list/add/remove/enable/disable/inherit` | Not implemented: no Skills Settings page in audited source | Partial: Settings page for a Manager's library with add, replace, file editing, removal, default and project activation/inheritance, following changes live ([use](web.md#managing-skills), [client](../ts/src/features/skills/skills-settings.tsx)); on a hub of several people also the skills it mirrors onto a person's nodes ([use](web.md#skills-on-every-node), [client](../ts/src/features/hub/skills-section.tsx)); no session activation |
| AI-01 | Supported: `ai list/models/login/set/disable`; `login` over a direct connection from Linux, not from Windows | Supported: Settings AI tasks account/login/model/effort flow | Not implemented |
| AI-02 | Partial: `ai status` returns derived data; no inline/ghost or per-session command UI | Supported: `/summary`, `/suggest`, inline Markdown and editable ghost acceptance | Not implemented |
| AI-04 | Supported: `ai title`, `ai title --text`, `ai set title` | Supported: AI tasks title profile, `/title`, `/title set`, two-row sidebar | Not implemented |
| AI-03 | Supported: `ai status/cancel`, recent task history with usage | Partial: subscribed to derived state, loading/errors and cancellation via turning tasks off; no full usage/status/cancel panel | Not implemented |

## Settings, operations, and platform differences

| ID | CLI | TUI | Web |
|---|---|---|---|
| OPS-01 | Supported: `version`, `use`, `self-update status/check` | Supported: Settings / `/settings` versions and channels | Partial: installed version, revision, channel and pin in [Settings / Installation](web-settings.md#installation) ([client](../ts/src/features/settings/components/installation-settings.tsx)); available upstream versions are not shown |
| OPS-02 | Partial: `manager records ls/set` for the limits per kind of record, the older budgets and turning removal off ([source](../cmd/cxz/records.go)); the client scroll window is the TUI's | Supported: Settings server retention, limits per kind of record, vendor stream and client scroll budgets | Partial: Settings → Session records sets the limits per kind of record; the overall budget, turning removal off and the scroll window are the TUI's |
| OPS-03 | Supported: `docker status/up/down/sync/prune` ([source](../cmd/cxz/docker_prune.go)); all but `sync` over any connection | Supported: engine status, activation/deactivation and build-cache cleanup | Supported: engine status, start with the saved settings, stop and build-cache cleanup in [Settings / Installation](web-settings.md#installation) ([client](../ts/src/features/settings/components/installation-settings.tsx)); where `host_changes` is on, mode, image and override are [edited and applied](web-settings.md#engine-settings) ([client](../ts/src/features/settings/components/host-engine.tsx), [host](../internal/hostadmin/engine.go)), but for the options that reach more of the host |
| OPS-04 | Supported: update/use/manager commands; bounded runtime recovery, per-project status and `self-update retry --server --project`; host/platform restrictions apply | Partial: frontend update toggle/status; pin/switch/rollback and project recovery retry remain CLI | Partial: automatic updates' state and channel in [Settings / Installation](web-settings.md#automatic-updates), paused and resumed where `host_changes` is on ([client](../ts/src/features/settings/components/host-updates.tsx), [host](../cmd/cxz/web_host_updates.go)); switching, pinning, applying and recovery are host commands, by decision |
| OPS-05 | Supported: `edit`, `config`, `github sync`, `gitconfig sync` on appropriate host | Not implemented: no host configuration/file-sync editor | Partial: shared files and file mappings in [Settings / Installation](web-settings.md#files-for-agents) ([client](../ts/src/features/settings/components/host-share.tsx), [host](../internal/hostadmin/share.go)) where `host_changes` is on; a mapping takes only files of the shared directory. `gitconfig sync` with per-project results in [Settings / Installation](web-settings.md#git-and-github) ([client](../ts/src/features/settings/components/host-git.tsx), [host](../cmd/cxz/web_host_git.go)) where `host_changes` is on; gh logins are shown, and synchronized on the host, by decision |
| OPS-06 | Supported: Manager/project logs (by alias, name, path or ID), `session logs` and doctor commands | Supported: `/logs` session/project reports | Not implemented |
| OPS-07 | Supported: `project shell/exec` with required host Docker access | Supported: `/terminal` with required local Docker access; no persistence after detach | Supported: Ctrl+Backquote or title-bar button opens the project PTY; folding retains shell state, session change/sign-out closes it; [contract](web-terminal.md) |
| OPS-08 | Partial: `terminal-info`, completion, Windows integration commands; no TUI recording command | Partial: `/record`/F9; shell completion and terminal registration remain CLI | Not implemented |
| OPS-09 | Supported: Manager and optional web gateway installation/uninstallation; web JSON settings, hub attachment in `web status` and running-gateway refresh on host self-update/use; purge on supported host | Not implemented: no installation-wide administration UI | Partial: the web gateway's addresses, certificate and container state in [Settings / Installation](web-settings.md#web-gateway) ([client](../ts/src/features/settings/components/host-gateway.tsx), [host](../cmd/cxz/web_host_gateway.go)), and saving its addresses where `host_changes` is on. Applying them, tokens, certificates, installation and removal stay on the host, by decision. The relay's state and client certificates in [Settings / Installation](web-settings.md#remote-access) ([client](../ts/src/features/settings/components/host-relay.tsx), [host](../cmd/cxz/web_host_relay.go)), and stopping and starting it where `host_changes` is on. Its address, certificates, installation and removal stay on the host, by decision. Workspace root, Manager image and a preview of another root in [Settings / Installation](web-settings.md#manager-installation) ([client](../ts/src/features/settings/components/host-install.tsx), [host](../cmd/cxz/web_host_install.go)). Installing, reinstalling and removing stay on the host, by decision |
| OPS-10 | N/A: the host itself | N/A: runs where a shell does | Supported: `host_changes` in `web.json`, off by default; [who and how](web.md#changing-the-host-from-a-browser), shown in [Settings / Installation](web-settings.md#host-settings) ([route](../internal/webui/host.go), [client](../ts/src/features/settings/components/host-access.tsx)). What can be changed is under the feature it belongs to, and besides: the Compose override and default template as [devcontainer defaults](web-settings.md#devcontainer-defaults) ([client](../ts/src/features/settings/components/host-devcontainer.tsx), [host](../internal/configeditor/host.go)), and [usage collection](web-settings.md#usage-collection), applied on the host ([client](../ts/src/features/settings/components/host-telemetry.tsx), [host](../cmd/cxz/web_host_telemetry.go)) |
| WEB-01 | N/A: browser-specific requirement | N/A: browser-specific requirement | Supported: installed same-origin gateway with token login/logout; local `npm run dev` proxies the gateway and signs in server-side from the installed token file; [development and authentication](web.md#developing-the-ui-against-the-installed-manager); a fronted connection that is not attached is shown as waiting and opened once it attaches ([states](web.md#connections-behind-a-hub), [client](../ts/src/app/connection-clients.ts), [hub](../internal/webui/connection_hub.go)). On a hub of several people: sign-in with an OpenID Connect provider ([private CA](web.md#several-people-on-one-gateway): `oidc.ca_file`) or the administrator token, the signed-in person in the profile menu, adding, renaming, rotating and removing nodes, the suspended nodes of people no longer admitted in an administrator's list, and keeping skills that are mirrored onto them, with per-node status and conflict resolution ([use](web.md#skills-on-every-node), [client](../ts/src/features/hub/skills-section.tsx), [hub](../internal/webui/skill_mirror.go)), and accounts in the same way with each node's login state ([use](web.md#accounts-on-every-node), [client](../ts/src/features/hub/accounts-section.tsx), [hub](../internal/webui/account_mirror.go)) ([use](web.md#attaching-your-own-machine-to-a-hub), [client](../ts/src/features/hub/nodes-section.tsx), [hub plan](plans/hub.md)); making, listing and revoking access tokens for the CLI ([use](web.md#using-your-nodes-from-the-command-line), [client](../ts/src/features/hub/tokens-section.tsx), [hub](../internal/webui/access_tokens.go)); the node side is `cxz web join` |
| WEB-02 | N/A: browser-specific requirement | N/A: browser-specific requirement | Not implemented |
| WEB-03 | N/A: browser-specific requirement | N/A: browser-specific requirement | Not implemented |
| WEB-04 | N/A: browser-specific requirement | N/A: browser-specific requirement | Not implemented |
| WEB-05 | N/A: browser-specific requirement | N/A: browser-specific requirement | Not implemented |
| WEB-06 | N/A: browser-specific requirement | N/A: browser-specific requirement | Not implemented |
| WEB-07 | N/A: developer npm workflow, not a cxz CLI command | N/A | Supported: separate payday WASM design sandbox with shared UI, scenario sessions, seed/pace and reset; production server not required |
| WEB-08 | N/A: browser-specific requirement | N/A | Supported: wide-view Monaco preview, explicit same-origin OpenVSCode devcontainer connection, project state and WASM fake connection; see [contract](web-editor.md) |
| WEB-09 | N/A: browser-specific requirement | N/A | Pending until this change merges: Settings → Logs, Worker/OPFS rotation, memory fallback, structured RPC/JS diagnostics, filtering/details/export/clear; [contract and source](web-client-logs.md) |

## Evidence and updates

Audit entry points in [CLI reference](cli.md), [CLI command construction](../cmd/cxz/commands.go),
[TUI slash registry](../internal/tui/commands.go), [TUI help](../internal/tui/help.go),
[Settings actions](../internal/tui/settings_page.go),
[MCP Settings](../internal/tui/settings_mcp.go), [skill commands](../cmd/cxz/skill.go),
[memory library](../internal/tui/memory_library.go),
[auxiliary AI](auxiliary-ai.md), and [remote platform restrictions](remote.md).

For a changed cell, include the implemented entry point and a merged PR/source
reference; describe the exact remainder if Partial. Do not replace implementation
status with First/Later or treat an open PR as complete. Re-audit the affected
cell when behavior changes, and update its contract only when the meaning changes.
