# TUI features in the web workspace

The TUI is [one conversation](tui.md). Projects, sessions, accounts, search, memory and
settings are here or in the [CLI](cli.md).

The web uses the Manager's existing resource APIs. Browser login bridges only
ephemeral provider input and output; it does not add a second session database,
authentication store, search index, or memory library.

## Resource views

- **Sessions**: create a session in a registered project, choose an account and
  [model](web.md#choosing-a-model), archive a conversation, and restore it. The session panel's management
  link opens this view even while another conversation is selected. Titles and
  aliases remain editable in session details; runtime controls stay in the
  composer menu.
  **Fork** branches a settled conversation into a new session in the same project,
  preserving its account, agent, current model/effort and permission settings.
  Earlier retained messages, task details and response timestamps are copied;
  subsequent messages belong only to their own session. Codex uses native thread
  forking and Claude uses native session forking, with separate private provider
  histories. The project workspace files remain shared. Pending questions and
  queued input must be resolved first, and running turns cannot be forked.
  Another project can be chosen in the dialog, with the account to use there, for
  a session that is stopped; the dialog says so for one that is running. See
  [into another project](session-lifecycle.md#into-another-project).
  Input sent to the source while its files are being copied waits for the copy;
  see [session lifecycle](session-lifecycle.md#forking).
  Fork saves the copy as a stopped session and opens its conversation.
  Choose **Start** in the copied session's menu to run its agent. If the
  account uses session-local OAuth, Start opens the provider login flow for
  the copied session. Canceling login leaves the stopped copy available.
  Brokered Codex uses its central account binding when the copy starts.
  The Manager and project runtime both need the updated Fork API; reloading Vite
  alone does not install the backend change. The WASM sandbox simulates forks.
  **Change account** in the composer menu rebinds the session to another account
  of the same agent, keeping its conversation and native provider history. A
  running session is stopped first after confirmation; the next Start asks for
  the new account's login when it uses session-local OAuth. Fork then Change
  account forks into another account. It needs the updated Manager and project
  runtime; the WASM sandbox has no accounts and does not simulate it. See
  [accounts](accounts.md#changing-a-sessions-account).
  **Permissions** in the same menu shows the session's saved approval policy and
  changes it between Ask and Full control, like the TUI's `/permission`. See
  [permission modes](approvals.md#permission-modes).
- **Projects**: the project page shows the
  [devcontainer configuration in effect](web.md#a-projects-devcontainer-configuration)
  and changes the file a project uses, recreating its container after
  confirmation and the trust question.
- **Accounts**: register isolated Codex or Claude authentication profiles and log
  in to them once, or for each session where a Claude account is set to that.
  The panel shows agent logo, display name and alias. Its add button opens a
  form beside the panel; selecting a profile shows its metadata, listed sessions
  and recorded usage in the main area. `AccountService.Status` reports saved
  login readiness and its scope; a logged-in central account does not offer an
  active login action. `AccountService.Logout` removes the central saved login
  and future token-supply authorizations after confirmation. Session-scoped
  profiles direct login management to their sessions.
  Missing session login opens the provider workflow before creation is retried
  with the same creation key. Other authentication errors are not retried.
  An existing session with a login of its own can log in again from its menu after
  stopping it.
  Credentials and login output are not persisted in browser storage or journals.
- **New sessions**: the [model each agent starts with](web.md#choosing-a-model)
  is set for the installation in Settings, with the model list each account
  reports and a refresh of it. The CLI uses it too, but does not set it.
- **Search**: search the server's retained conversation index across projects,
  filter by project, match type, tools, case and UTC date window, continue result
  pages, and open the matched event. Index progress, unavailable projects and
  trimmed conversations are reported instead of appearing complete.
- **Shared memory**: a recent-first document browser with owner identity and update
  time, a reading view, separate Edit/Save/Cancel and read-only source inspection.
  Migration labels stay available under Document details and are preserved during
  user-label edits. Search names/body,
  filter labels, preview/edit Markdown, create/copy, rename, inspect versions and
  contextual diffs, restore old bodies as new revisions, trash/restore/purge.
  Body saves carry revision and metadata version checks; conflicts preserve drafts.
  Deletion, purge and discarding changes require confirmation. An editing-session
  context and collection/snapshot hierarchy are no longer required.
- **Auxiliary AI**: configure the account, model and effort for summary,
  suggestion and title tasks, including the helper's provider login. Each session
  has automatic execution preferences, manual execution, cancellation, results
  and task usage. A suggestion can be inserted into the composer.
- **Activity**: inspect active sessions and pending requests, retained conversation
  statistics with coverage information, and provider-reported background work.
  The statistics window is explained in the view; token and cost coverage are
  separate from billing and account lifetime usage. Background work is refreshed
  only while its view is open and the tab is visible.

- **Skills**: the Manager's skill library in Settings, with adding from a folder,
  an archive or a URL, download,
  file editing, defaults, per-project activation and removal. A session's own
  decision is made with the CLI. See [managing skills](web.md#managing-skills).
- **MCP servers**: registration, editing without reading secrets back, defaults,
  per-project activation, and each session's connection states, logs and
  reconnect. See [managing MCP servers](web.md#managing-mcp-servers).

- **Host settings**: [Settings → Installation](web-settings.md#host-settings)
  says whether this browser may change the settings of the installation's host,
  which its gateway decides and by default refuses.
- **Files for agents**: read, edit, add and delete files of the shared directory
  and the mappings that copy them, with changes from the web allowed. Mapping
  any other file of the host stays on the host.
- **Web gateway**: see its addresses, certificate and token state, and save new
  addresses for `cxz web up` on the host to apply.
- **Remote access**: see the relay and its client certificates, and stop and start
  the relay. Its address and certificates are managed on the host.
- **Manager installation**: see the workspace root, the Manager's image and the
  projects that another root would leave outside. Changing them stays on the
  host.
- **Git and GitHub**: copy the host's Git configuration to projects, with each
  one's result, and see whom gh is logged in as. Copying that login stays on the
  host.
- **Engine settings**: edit the shared engine's mode, image and override, and
  apply them after confirming what that interrupts. Options that reach more of the
  host are edited there.
- **Automatic updates**: their state and channel, paused and resumed. Choosing a
  version or a channel, and applying an update, stay on the host.
- **Devcontainer defaults**: edit the shared Compose override and the default
  template, agreeing to what they newly reach on the host, which each project is
  still asked about before it starts, and see which projects
  use the template or need to be recreated.
- **Usage collection**: see and save how long usage is kept and how large its
  queue may get, apart from what is in force. Applying it stays on the host.

## Composer support

The composer menu and local slash commands open shared memory, usage, background
work and auxiliary controls without sending these commands to the agent.

`@alias` suggestions contain only other listed sessions in the current project.
The caret remains in the editor; the suggestion matrix supports directional
navigation, Enter/Tab acceptance and Escape dismissal. The inserted alias is
ordinary prompt text, just as in the TUI.

`/@redact` and the composer menu's secret action create a secret file through the
existing Manager API. A chip replaces the typed directive and only the file
reference enters the prompt and saved draft. Secret bytes are never saved in
browser storage. Chips are bound to the session and run; an earlier run's chip
cannot be sent. The agent can read the referenced file.

A queued message stays outside the transcript until it is delivered. Its current
text is recovered from the session snapshot and kept up to date by live events.
Cancel removes it; Recall returns it to an empty editor after cancellation is
confirmed by the server. A queued receipt does not animate a new conversation
card or force a scroll jump.

## What the web does not have

- In the CLI: devcontainer registration, the overall history budget and turning removal off,
  and changing the version or channel. The web sets the
  [limits per kind of record](history.md), shows the
  [version](web-settings.md#installation), and pauses and resumes automatic updates
  where [host settings](web-settings.md#host-settings) may be changed from it.
- In the CLI: session, project and Manager logs.
- In the TUI: debug recording.
- In the TUI: MCP requested-schema forms and their dedicated accept/decline/cancel workflow.
- In the TUI: composer multicursor, line movement and line duplication shortcuts.
- In the TUI: host-side filesystem workflows.

This list describes interfaces still missing from the web, not absent Manager
capabilities. Normal approval questions, uploads, paths/downloads, terminal panes,
model/effort selection with catalog refresh, and conversation summaries already have web interfaces.

## Development and rollout

The frontend needs the updated web server for `/login/` WebSockets and the direct
Manager Connect structure. A Vite refresh alone does not update an installed Go
web server. Provider login requires a real Manager; isolated resource stories
use typed in-memory clients and do not contact providers. The WASM simulation
still covers its original conversation scenarios and reports unavailable APIs
for resource features it does not simulate.

Resource components are grouped under `ts/src/features`, route views under
`ts/src/pages`, and shared presentation under `ts/src/shared/components`.
They reuse the UI package's menus, buttons, dialogs and source editor. CSS tokens
and component implementations remain the source of truth for layout and timing.
