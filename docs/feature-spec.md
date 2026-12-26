# Feature specification

This document defines user-visible capabilities and their behavioral contracts,
independently of a client's layout or implementation schedule. Stable IDs connect
it to the [client support matrix](client-support.md) and
[mobile web plan](plans/mobile-web.md).

A requirement here is **not a claim of implemented support**. Current support,
partial implementations and pending PRs belong only in the support matrix. Mobile
priorities and unresolved delivery choices belong only in the plan. The detailed
linked guides explain existing behavior; correct these documents when code changes.

## Projects, sessions, and navigation

| ID | Capability | Behavioral contract |
|---|---|---|
| NAV-01 | Projects and sessions | List project/session identity, aliases, agent and state. Show which sessions wait for a person, and put recent activity first where the order is not the person's own. Distinguish stopped or down resources from permanently deleted data. Web panels keep their heading outside the scrolling list, highlight the current session and reveal a handle-only scrollbar on panel hover. Panel handles share the conversation handle's color and enlarge on pointer approach. Hidden list content fades into the panel background at each obscured edge; faster scrolling lengthens the outgoing fade, then it settles. The heading and handle remain above the fade. |
| NAV-02 | Session navigation | Open a named session directly, at a given position if asked, and retain each session's draft (also from one run of a client to its next, on that computer only and never with a secret). A client that shows one session never replaces it with another by itself, also when the session is erased or its connection drops, and leaves choosing one to the session list (NAV-01). A client with a session list also switches sessions in place and navigates session-only back/forward history. |
| SES-01 | Session creation | Choose workspace, account and supported model; complete required provider authentication before starting a session, on another machine as on this one. Where nobody can complete it, refuse before anything is made and say what to run. A missing login is a refused precondition naming the account, not a server error. |
| SES-02 | Names and aliases | Change supported project/session metadata without changing resource identity. Validate aliases and report ambiguous targets. |
| SES-03 | Session lifecycle | Distinguish interrupting a turn, stopping an agent, resuming, confirmed restart, and client detach. Detach must leave server work running. Interactive clients show when a resume request is pending. |
| SES-04 | Session removal | Stop retains data; Erase permanently deletes one session with confirmation. Clients decide visibility; there is no server archive/restore state. |
| SES-05 | Session transfer | Export a settled session to a file and import it as a new stopped session in a project of any installation, preserving event order, sequence numbers, times and response references and recording its origin. Never carry a login: the session continues under an account of the destination, and whether a provider accepts another account resuming a transcript is untested. The source is not changed; removing it is a separate SES-04 action. Refuse incomplete or damaged files, at the server as well as the client, and leave no session after a failed or interrupted import. Answer a repeated import with the session it already made, and never touch a session another import or creation made. Kubernetes projects are not supported yet. See [moving a session](projects.md#moving-a-session-to-another-installation). |
| PRJ-01 | Project lifecycle | Register, provision, start, down, recreate and purge owned projects with explicit workspace, container and data consequences. An accepted start, stop or image build runs to its end whether or not the client stays, repeated starts join, a stop interrupts a start, and the reason a start failed stays on the project. A workspace path that cannot be used is refused with the rule it breaks and the workspace root. |
| PRJ-02 | Devcontainer configuration | Resolve project configuration, default templates and project-name variables; expose the effective rendered configuration. Take a project's configuration only from its workspace, wherever links lead, and give out no other file of the server's host; say what was left out. Say which projects use the default template, and whose container was made with files that have changed since. Changing the file a project uses recreates its container, so say what is lost before doing it, keep the trust decision, and find out what would be refused or asked while the old container is still there. A backend that cannot run part of a configuration refuses it, naming the part and an alternative, and never drops it silently. Before a configuration is used, show a person what it asks of the host, by the project's own files or by the installation's template and shared override, and start it only once they trust it; remember the answer for that configuration and ask again when it or what it reaches changes. What cannot be judged is said, not passed over. An access token cannot give that answer. See [what is seen](security.md#what-the-trust-check-sees). |
| PRJ-03 | Idle projects | Where projects share a cluster, optionally take down a project that has been idle for a configured time and keep its data. Never while a turn, tool, approval, command or used terminal is in progress. Bring it back, with the sessions that were running, when a person uses it, once for everybody who asks at the same time; do not bring it back for reading, nor one a person stopped. Show it as asleep and not as stopped. |

## Conversation, input, and files

| ID | Capability | Behavioral contract |
|---|---|---|
| CHAT-01 | Conversation events | Show assistant output, tool activity and turn state from recorded/streamed events without duplicating events on reconnect. Keep protocol raw records, polling and control bookkeeping out of the transcript while retaining them for replay and metadata. Represent successful turn completion in its loaded final response footer without a duplicate status row; preserve failure, interruption and unmatched notices. Fill sparse rendered history without requiring overflow first and preserve reading anchors during paging and resize. |
| CHAT-02 | Formatted responses and copying | Render Markdown/GFM, highlighted code and safe links; copy code without display padding while retaining source indentation. |
| CHAT-03 | Tool inspection | Inspect recorded tool input and output separately, including raw content when a normalized preview is unavailable. Say what was removed or not recorded, with its size and when it went, rather than showing it as empty. Group a tool call, correlated approval, output chunks and result by run and execution ID at the original call position; preserve unrelated requests and history-edge results. |
| CHAT-04 | History navigation | Load retained history in a bounded window, preserve browsing position and provide follow-latest, pinned prompt and jump-to-bottom navigation. Web history uses larger indexed pages and prefetches in the direction of travel before reaching the loaded edge, with a larger bounded cache and a virtualized DOM. |
| CHAT-05 | Usage and quota | Distinguish turn metrics, session totals, account quota and auxiliary usage. Show only provider-reported metrics; absent data is not zero. Inspect every reported account-quota window separately with its own remaining value and reset time; see [quota telemetry](quota-telemetry.md). A total over several connections counts each installation once by the [ID it reports](installation.md#installation-id), says which connections it could not tell apart, names the connections it could not ask instead of counting them as zero, and joins accounts only by profile key. Managed usage analytics survive display-history pruning within their own retention period; see [managed telemetry](managed-telemetry.md). |
| CHAT-06 | Context report | Provide normalized Summary and original Raw context views while preserving provider availability and idle requirements. |
| CHAT-07 | Agent context compaction | Invoke native provider compaction on an eligible idle session. This does not prune the cxz journal or compact shared memory. |
| CHAT-08 | Model and effort | Discover provider model/effort choices and apply supported selections; show unsupported operations without inventing catalog entries. Show when the catalog was recorded and let a person ask the provider again. A default for new sessions never changes an existing one, and a client says where it is kept: the installation keeps one per agent for all of its clients, and a client's own comes before it. |
| CHAT-09 | Background tasks | Inspect background tasks reported by the provider; do not infer support from unrelated session state. |
| INPUT-01 | Draft editing and send | Edit multiline drafts, move/select text, retain per-session drafts and explicitly send. Paste and dictation must not submit automatically. |
| INPUT-02 | Action discovery | Expose local help and discoverable actions without sending help requests to the agent. UI controls may replace slash commands. |
| INPUT-03 | Pasted text | Represent large pastes as editable-position chips with original-text/file modes, preview, removal and expansion. Preserve original content or report inability to expand. |
| INPUT-04 | Container paths | Complete and preview paths in the selected project container; distinguish these paths from client and Manager-host files. |
| FILE-01 | File attachments | Upload client-selected files to the selected project with progress, retry and chip removal. Removing a reference need not delete a stored file. |
| FILE-02 | File downloads | Download a regular container file, report transfer progress and allow cancellation. Destination handling is client-specific. |
| INPUT-05 | Secret input | Collect a secret separately from ordinary prompt text and send a protected file reference. Enforce transport rules; do not degrade silently to plain prompt text. |
| INPUT-06 | External text input | Accept text produced by OS keyboard/dictation facilities where the environment supports them. cxz does not promise its own STT engine. |
| INPUT-07 | Session mentions | Discover other unerased sessions within the current project, filter by alias and insert a plain-text mention without sending the draft or reading conversation bodies. |

## Approvals, questions, and authentication

| ID | Capability | Behavioral contract |
|---|---|---|
| AUTH-01 | Manager connection | Select and identify the connected Manager using a supported authenticated transport; inspect saved connections without contacting servers. Support explicit client-loopback SSH port forwarding with a visible foreground lifetime, preserving remote work on disconnect; do not imply that forwarding changes HTTPS identity. Reach a node through a hub of several people with a personal access token kept privately on the client, without a route or certificate for it; refuse terminals, logins, uploads and secret entry there, and refuse rather than redirect commands about the local machine. Distinguish local-client state from server state. |
| AUTH-02 | Agent accounts | Register, list, authenticate and inspect accounts while respecting provider-specific central/project/session credential bindings. Remember which provider account an account logged in to, and refuse a later login that reaches a different one until a person says the change is deliberate; an alias is a label and does not by itself decide which account a session spends. Retire an account without erasing anything: refuse it for new sessions, forks, imports, account switches, AI tasks and logins, keep its sessions usable, show it as retired, and allow it to be restored. On a hub of several people, a person may keep accounts at the hub, which owns what describes them and makes each one the same account on every node of theirs; logins stay on each node, and an account removed at the hub or kept off a node is retired there, never erased. See [accounts](accounts.md#accounts-kept-at-a-hub). |
| APPROVAL-01 | Approval decisions and inspection | List pending approvals, inspect original requests, and allow/deny the intended session/run/request. Retain inspectable completed approval records; approval is not execution success. |
| APPROVAL-02 | Questions | Support provider choices, supported multiselect, Other text, navigation and explicit submission. Canceling a dialog must not become denial. |
| APPROVAL-03 | Permission policy | Persist FULL/ASK policy on the server so it continues while clients are closed. Questions and unsupported requests still need their defined handling. Clients show the saved policy, not the requested one, and a control other than a typed command confirms FULL. |
| APPROVAL-04 | MCP elicitation | Handle consent, structured forms and URL requests, including fieldless decisions. Preserve server identity, message and raw request for inspection. |

## Memory, extensions, and auxiliary AI

| ID | Capability | Behavioral contract |
|---|---|---|
| TASK-01 | Project shared work | Maintain project-local TODO records with versioned edits, atomic session/run claims, explicit release, live state subscriptions and project-scoped retained change-history metadata. Preserve work and conversation references after session removal; distinguish these records from provider background jobs and auxiliary tasks. See [Task API](tasks.md). |
| MEM-01 | Shared memory browsing | Browse/search project Markdown and snapshots; distinguish own/other session memory and frozen copies. |
| MEM-02 | Memory lifecycle | Snapshot, copy, combine, rename, import Markdown, trash, restore and permanently remove with ownership and revision checks. |
| MEM-03 | Native agent data | Withdrawn: browsing original provider memory/history files, apart from shared cxz Markdown, and copying them into another session. The files stay in the project's state. A session is continued elsewhere by forking (SES-01) or moving (SES-05) it. |
| MEM-04 | Memory maintenance | Maintain topic documents, review temporary information against recorded conditions and preserve valid decisions. This is agent guidance, not automatic deletion or a separate compact UI. |
| MEM-05 | Cross-session conversation reference | Resolve project session aliases to UUIDs; search retained events by text/RE2 and time using metadata-only results, then read selected events or export bounded JSONL snapshots. Preserve retention boundaries and secret-file references. |
| MCP-01 | MCP configuration | Register/edit/remove servers; manage global activation defaults and independent project overrides/inheritance. Replies name stored environment variables and headers but never carry their values, and an edit can keep a value by its name. |
| MCP-02 | MCP operations | Show what each session started with and what waits for its next start; inspect server logs and reconnect the selected session MCP without implicitly restarting its agent. |
| SKILL-01 | Skills configuration | Manage the Manager's skill library, its files, and global/project/session activation/inheritance; say that changes apply at the next agent start. On a hub of several people, a person may keep skills at the hub instead, which owns their contents and default and mirrors them onto that person's nodes; project and session activation stays on the node. Show, for a project or a session, where each skill came from (hub, user, repository) and what is shadowed, and switch what Claude is given of the repository on or off, by default and per project. See [skills](skills.md#skills-kept-at-a-hub) and [what the repository has](skills.md#what-the-repository-has). |
| AI-01 | Auxiliary profiles | Configure task account, authentication, model, effort and enabled state. Reuse the appropriate auxiliary auth and never silently switch profiles. |
| AI-02 | Summaries and suggestions | Show inline summaries and suggestion drafts with loading/errors. Preserve per-session on/off and one-shot behavior; accepting a suggestion does not send it. Keep a summary per turn for a bounded history, not only for the turn in progress, and deliver derived state as it is produced rather than by polling. |
| AI-04 | Session titles | Generate a draft on first input and finalize after three successful turns; allow manual naming/regeneration and preserve alias/UUID identity. |
| AI-03 | Auxiliary operations | Inspect derived task status/usage and cancel derived work independently of the source agent turn. A task record outlives the turn that produced it, within a bounded per-session history. |

## Settings, operations, and platform differences

| ID | Capability | Behavioral contract |
|---|---|---|
| OPS-01 | Version identity | Identify client, Manager and available upstream versions/channels; do not present one component version as all components. A client that cannot change the version says where it is changed. |
| OPS-02 | History budgets | Configure server display-history retention, the verbatim vendor stream budget, and the client rendering window separately; state when records are permanently pruned. Bound each kind of record apart from the others so neither telemetry nor tool output can evict what was said; remove the contents of old work before the fact of it, keep present values once, and record what was removed. Let the limit of each kind be set for the installation, confirm a change before it removes anything, leave sessions from before the limits to the rule they were recorded under until a person confirms that the limits include them, and say which projects did not take it. Do not record the provider's verbatim replies to cxz's own requests by default; record in the conversation which policy it was recorded under, from where on. |
| OPS-03 | Docker maintenance | Inspect engine health/cache and explicitly activate, deactivate or clean unused build cache with the appropriate confirmations. Engine settings belong to the installation host: no web gateway passes them on, a browser or an access token starts the engine only as its host has saved it, and a client that cannot write them does not offer to edit them. The same goes for the shared Compose override and the default template. A Kubernetes installation has no shared engine and says so. |
| OPS-04 | Updates and recovery | Check and configure updates, switch channel/pin and recover via rollback; bound automatic runtime recovery retries, expose per-project retry state and allow explicit safe retry; report component-specific restart consequences. An automatic update of a client is applied when it next starts, never under an open conversation, and one that cannot be applied does not keep the client from starting. Refuse to continue a session that a newer version recorded in a format this one cannot write, name the version to use, and keep it readable. |
| OPS-05 | Host configuration | Edit host settings/shared sources/file mappings and synchronize gh credentials or gitconfig without confusing client files with server files. A browser maps only files of the shared directory, since a mapping of any host file would disclose it. A browser may have a gitconfig without credentials copied again, but not gh credentials; it names whose they are and never shows them. Say when the host has no gh credentials to synchronize. |
| OPS-06 | Diagnostics | Inspect session/project/Manager diagnostics and provisioning logs with source identity and bounded presentation. |
| OPS-07 | Container terminal | Provide shell/exec access where supported, distinguish shell lifecycle from agent lifecycle and disclose connection requirements. |
| OPS-08 | Frontend integration | Provide platform-specific diagnostic recording, terminal diagnostics, completion and terminal registration; do not treat these as server features. |
| OPS-09 | Installation lifecycle | Install/uninstall Manager and an optional persistent HTTPS web gateway; web settings accept file defaults and CLI overrides. Host self-update/version switching refreshes a running gateway while preserving settings and agent work (version switching still interrupts agents by its own contract). A browser may save the gateway's addresses but not apply them, since that replaces the server it is talking to; it never replaces tokens or certificates. A browser may stop and start a relay that the host set up, but neither set one up nor issue or revoke its certificates. Say which projects another workspace root would leave outside before a reinstallation. Purge installation-owned resources with explicit destructive scope, including what Compose made for its projects from the built-in devcontainer, and never what only a person declared. |
| OPS-10 | Host settings from a browser | Change settings of the installation's host from a browser only where that gateway's configuration opts in, for the installation's owner, with a live session and the exact origin; never with an access token. Otherwise show them read-only with the host command. Log who changed what from where, without contents but with the access to the host that was agreed to. Engine settings are saved apart from being applied; applying them to a running engine needs an explicit agreement to end what runs in it, and the options that give the engine more of the host stay there. The shared Compose override and the default template are edited so that nothing makes the host read another file or variable or run a command, and what they newly give containers of the host is listed and agreed to before it is saved, which is no project's answer; a file behind a symbolic link stays with the host. Usage collection is saved, and shown apart from what is in force until the host applies it; it cannot be turned off. Never switch versions, write credentials or keys, run a given command or uninstall. See [authority](security.md#changing-the-host-from-a-browser). |
| WEB-01 | Browser access | Provide HTTPS, trusted certificate handling, browser authentication/logout and expired-session handling. Local Vite development may proxy the installed gateway and exchange its token file for a browser session server-side; never expose that token to UI assets or browser storage. A gateway may instead be a hub of several people, who sign in with an OpenID Connect provider, which may be behind a private CA; only its administrators reach the hub's own installation and configured connections, and each person reaches the gateways they attached with a one-time join token, which nobody else does. They add, rename, rotate and remove those in the browser, which shows who is signed in and offers nothing of the hub's own installation to somebody who may not use it. Somebody its configuration or provider no longer admits is suspended: their sessions end and their nodes are refused, an administrator sees those as suspended, and nothing is deleted, so that admitting them again restores it all. Such a hub also keeps each person's skills and mirrors them, with their default, onto every node of theirs, without replacing what was edited on a node: that is shown as a conflict for its owner to resolve per node. It keeps their accounts the same way, without any login, shows how each node stands with each login, and lets a person keep an account off a node, remove and restore it, and take up one that only a node has. Each person can make, list and revoke access tokens for their own programs, shown once and always with an end; a token reaches what its owner reaches, on listed routes only, and never terminals, the UI or token management. See [the plan](plans/hub.md). A gateway fronting other installations distinguishes a connection whose gateway is not attached, which is waited for, from one it could not reach, and a gateway that attaches to a hub reports whether it is attached. |
| WEB-02 | Browser reconnection | Recover from suspension/disconnection using event cursors and current state; handle history gaps without stopping agents or resolving requests. |
| WEB-03 | Browser mutation recovery | Recover an unknown send/decision outcome without duplicate execution or applying a decision to a new run; do not blindly retry. |
| WEB-04 | Mobile interaction | Support phone viewports, touch, soft keyboard, accessible controls and background/resume without keyboard-only required actions. |
| WEB-05 | Installable web app and notifications | Support home-screen installation and completion/approval push with explicit permissions, subscription lifecycle and notification-content policy. |
| WEB-06 | Additional mobile connection modes | Evaluate multiple Managers, direct SSH and native shell integration separately; desktop connection support does not establish mobile support. |
| WEB-07 | Design sandbox | Preview the shared web UI with isolated simulated sessions and timed fake-agent events, reproducible seeds and reset. No real accounts, tools or project mutations; distinguish design fixtures from production integration tests. |
| WEB-08 | Workspace editor | At 1600px available width, show an 800px conversation and separate read-only project file preview. Explicit Connect opens the selected session project devcontainer through an authenticated IDE tunnel; isolate project state and support fake sandbox connections. See [contract](web-editor.md). |
| WEB-09 | Browser diagnostics | Inspect client errors and RPC connection/retry/recovery history with source/resource identity, bounded local retention, filtering, details, export and deletion. See [contract](web-client-logs.md). |

## Shared contracts

Stateful clients use the same server authority for agent lifecycle, approvals,
auxiliary execution and memory ownership. Equivalent actions may have different
controls, such as touch buttons instead of shortcuts or file pickers instead of
client paths. A raw event stream alone does not implement a visual inspection UI.

- Concurrent clients converge on messages, session state and pending requests.
- Reconnection deduplicates events and explicitly handles expired history cursors.
- Mutation recovery does not blindly resend an operation with an unknown outcome.
- Unsupported operations and absent provider metrics are explicit. Never silently
  substitute an account, model, project or session.
- Preserve ordinary drafts during supported navigation and transient failure;
  keep secrets out of ordinary draft persistence. Persistence across page reload
  is a separate browser design decision in the mobile plan.
- Destructive actions distinguish retained state from irreversible deletion.
- Code copying separates source indentation from presentation padding.

## Detailed references

- [Projects](projects.md), [accounts](accounts.md), [remote access](remote.md),
  [CLI reference](cli.md), [TUI](tui.md).
- [Approvals](approvals.md), [history](history.md), [security](security.md).
- [Memory](memory.md), [MCP](mcp.md), [skills](skills.md),
  [auxiliary AI](auxiliary-ai.md).
- [Settings](settings.md), [Docker](docker.md), [updates](updates.md),
  [installation](installation.md), [architecture](architecture.md).

## Change discipline

Every user-visible feature PR updates the relevant contract here and its current
client cells in the support matrix. Keep IDs stable; describe removal explicitly
instead of deleting a row to hide a gap. Link implementation evidence and tests
where behavior changes. Update the mobile plan only when scope or sequencing
changes, not merely because a desktop implementation landed. Documentation-only
edits do not need artificial runtime tests.
