# Browser settings

## Staying in place while topics load

All topics are on one page and load at their own pace. The page keeps what
somebody looks at where it is while others change their height. One thing is held
at a time (`settings-hold.ts`):

- the topic that was gone to by a link or the navigation, at the top;
- then what was pressed or typed in, until the next scroll;
- after a scroll, the last topic whose title is in view or above it: its title,
  or the first thing of it in view. So what comes in above a topic that came into
  view pushes up what is before it, and not that topic down.

The browser's scroll anchoring is off there. Chromium and Firefox hold the first
thing in view, often the end of a topic that is still loading, and WebKit holds
nothing. In WebKit a correction would stop a scroll in progress, so it is made
when that scroll ends.

A topic or section leaves as much room while it loads as it took the last time in
[this browser](web-browser-state.md), or usually takes.

## Installation files

In **Settings → Connections**, the active connection's row menu shows its shared
Compose override and default devcontainer template, read-only, with the
connection's address. These files live on the installation's host.

They are not changed here unless the host allows it as
[devcontainer defaults](#devcontainer-defaults); the same menu then opens the
editor. They set the mounts and privileges of the
projects' containers, so whoever writes them has the host, and a gateway refuses
to pass such a change on from a session or an access token; see
[what a browser cannot set](security.md#what-a-browser-or-an-access-token-cannot-set).
On the host, run `cxz edit docker-compose`, or edit the `devcontainer` directory
beside `settings.jsonc`. See [Compose override and default templates](docker.md)
for scope and application.

`cxz web serve` reads the host's files directly. For a containerized gateway,
refresh it with `cxz web up` after updating cxz, then run
`cxz web config-editor` on the same host with the same cxz state directory, and
keep that process running to see the files. The gateway connects to its private
Unix socket and uses the existing browser sign-in. Use the host user who owns the
configuration files. The files are unavailable in the WASM sandbox.

What a project's container was built with is on its
[project page](web.md#a-projects-devcontainer-configuration).

## Installation

**Settings → Installation** (`/setting/installation`) is about the server behind
the selected connection, not this browser. It is read when the topic comes into
view.

**Version** shows the manager's version, revision, channel and pin. It cannot be
changed here. An explicit switch interrupts running work and replaces the
gateway that serves the page, so the page lists the commands to run on the
installation's own host instead: `cxz use`, `cxz self-update check --server` and
`cxz self-update apply --server`. See [updates](updates.md). Whether automatic
updates are enabled is not reported by the RPC; use
`cxz self-update status --server`. On Kubernetes the version is the image tag of
the manager's Deployment and no command is shown.

**New sessions** has the model that new sessions of each agent start with here, for
everyone who uses this installation; see
[choosing a model](web.md#choosing-a-model). A choice is saved at once and changes
no existing session. The list is what one account of that agent reports, picked
under **Model list from** when there are several. The line below says which
account and when it was asked, and **Refresh choices** asks the provider again.
Nobody has to be logged in: without a login under Auxiliary AI the list is what the
agent offers to anyone, and the line says so. **Another model…** takes an ID or
alias typed by hand, which is not checked against the list, also where there is no
account yet or no list. A
default that the account does not report stays in the list. If this browser has a
default of its own, the row says so and can remove it. There is no default effort:
a session is created with a model only, and its effort is chosen in the composer.

The manager keeps the choice, so each connection has its own. Behind a hub that is
each node: what is set on one is not copied to the others. A manager without the
call says that it needs an update, and its sessions start from the browser's
default or the provider's.

**Docker engine** shows the [shared engine](docker.md)'s state, mode, image and
build cache, and has three controls:

- **Start** applies the settings already saved on the installation. It is
  disabled while the saved mode is `off`.
- **Stop** asks first. It interrupts Docker work of every project; images,
  volumes and build cache stay. Starting a project starts the engine again while
  the mode is `dind`.
- **Clean build cache** asks first, then deletes unused build cache only.

Mode, image and override are not edited here. They belong to the host's
`settings.jsonc`, from which `cxz docker up` publishes them, and a value saved
from the web would be overwritten by the next one. Kubernetes installations have
no shared engine, and the page says so.

### Host settings

**Changes from the web** says whether this page may change the settings of the
installation's host, and whether the gateway reaches that host. Changing them is
off by default; [turning it on](web.md#changing-the-host-from-a-browser) is done
on the host. While it is off, what the page shows of the host is read-only and
comes with the command to use there. If the gateway cannot reach the host, the
page explains how to start the helper. It reports a missing settings endpoint
or an unavailable topic separately. A containerized gateway reaches the host
through `cxz web config-editor`, as for the [installation files](#installation-files):
it has to be running there, and serves both.

**Record of changes** lists the last 50 changes that were asked for, refused ones
too, with who asked and from which address. It can only be read;
[`cxz web audit`](web.md#changing-the-host-from-a-browser) shows more on the host.

#### Files for agents

The files of the installation's shared directory (`${CXZ_SHARE_DIR}`), and the
[mappings](settings.md) that copy files of the host to agents, each with
its source, its destination in the container and the agent it is for. The same
things as `cxz edit share` and `cxz config files` on the host.

- With changes allowed, files are read, edited, added and deleted, and mappings
  added and removed. Contents are read only then: they need the trust that
  writing them does.
- A new mapping copies from the shared directory only. A mapping of another file
  of the host is shown, and can be removed, but is added on the host.
- What agents could not be given is not saved: over 512 files or 2 MiB in all,
  two mappings to one destination, a link or a special file.
- A change is saved on the host and published to the Manager. If publishing
  fails, the page says so and **Publish again** retries it. A directory goes with
  the last file deleted from it, unless a mapping copies it. An agent gets the
  files when it starts next. Files it already has stay, also after a mapping or
  a file is removed.
- A file or a list of mappings that changed on the host meanwhile is not
  overwritten; open it again.

#### Web gateway

The gateway behind this page: its browser address and listen address, how it is
encrypted, whom the certificate is for and when it expires, whether the sign-in
token is there, and whether the running container is older than the Manager. The
token and the private key are never shown.

- With changes allowed, **Change addresses** saves `listen` and `origin` in
  `STATE/web.json`. What `cxz web up` would refuse is refused here too, and so is
  an address that the certificate is not for. An installation configured by
  flags or by another file has nothing to edit here.
- Saving applies nothing. `cxz web up` on the host does, and the page shows both
  the saved and the served address until then, and names other settings of
  `web.json` that are saved and not applied. Afterwards the old address stops
  working: open the new one and sign in again. Agents keep running.
- Replacing the sign-in token, the certificate or its key stays on the host, with
  the commands shown.

#### Remote access

The [relay](remote.md#on-the-host-run-a-relay) that cxz's own clients come in by:
whether it runs, where it listens, the installation's root fingerprint, and the
client certificates that were issued, with their serials, dates and whether they
are revoked. Looking at it creates neither a relay nor a root.

With changes allowed, **Stop** and **Start** act on the relay that `cxz expose up`
made. Stopping disconnects every client that came through it; it asks first, and
agents keep running. A relay older than the Manager is brought up to date on the
host. Where it listens, and issuing and revoking certificates, stay on the host:
each writes certificates, and the root key is there.

#### Manager installation

What `cxz install` was given: the [workspace root](installation.md#the-workspace-root)
that every project has to be inside of, and the Manager's image. It is read from
the running Manager, and an installation that was started and is not what runs is
named.

**Preview another workspace root** lists the projects that would be outside and
shows the command that changes it. It changes nothing itself, whatever
`host_changes` says: the root decides which directories of the host projects can
mount, and the image is the version of cxz. `cxz install --recreate` on the host
checks the path and the Manager's ownership. The command keeps the image, since
without one `--recreate` builds another.

#### Git and GitHub

Two things that projects take over from the host's user, apart from each other.

- **Git configuration**: how many files it has, and the projects it is for. With
  changes allowed, **Copy Git configuration** does what
  [`cxz gitconfig sync`](accounts.md#host-git-configuration) does: running
  projects get it at once, without restarting an agent, and the others when they
  start next. Each project says what came of it. A configuration that holds a
  credential itself -- a header, a token, an address with a password -- is copied
  on the host only; the page names the settings, not their values.
- **GitHub CLI login**: the hosts that gh is logged in to, and as whom. Copying the
  login writes its token into projects, which stays on the host:
  `cxz github sync`. The token is not read for this page, and is in no answer and
  no log.

#### Engine settings

What the host has saved for the [shared Docker engine](docker.md#the-shared-docker-engine),
apart from the state of the engine that runs: `docker.mode`, `docker.image` and the
`services.dind` override of `docker.compose` in `settings.jsonc`.

- With changes allowed, **Edit engine settings** saves them there, comments
  included. The engine is unchanged by that, and so is what the Manager has:
  projects keep starting with what was applied last.
- **Apply to the engine** does what `cxz docker up` does, or turns the engine off.
  Other settings than before restart it, which ends every project's Docker builds
  and containers in it. The page says so first, and the host refuses it for a
  running engine unless that was agreed to. Agents keep running.
- Of the override, `volumes`, `devices`, `cap_add`, `security_opt`, `sysctls` and
  `command` are changed on the host only, since they give the engine more of the
  host. So is a variable of the host's environment, which `environment: [HOME]`,
  `HOME:` without a value or `$HOME` would hand to the engine; give the value
  itself. So is an override that is a file outside the state directory. The engine
  is privileged, so an image is trusted with the host as well.
- What the override says is read, like a shared file, only with changes allowed,
  since its `environment` may hold a credential.
- Clearing the override stops using its file, `docker-engine.yaml`, and does not
  delete it. An override can be set here again as long as the file is what was
  last written here. If somebody changed it on the host, it is theirs: select or
  remove it there.

#### Automatic updates

Whether the installation updates itself, its channel, and what came of the last
look at it: what `cxz self-update status --server` says.

- With changes allowed, automatic updates are paused and resumed there. Resuming
  is confirmed first, since a new version then restarts the Manager and agents
  once their sessions are idle. Running work is waited for.
- **Let the hub start updates** agrees to
  [updates from the hub](updates.md#updates-started-from-a-hub) that the installation is
  attached to, and **Take no updates from the hub** takes that back.
- None of this is changed through a hub. The page says so there; open the installation at
  its own address, or use its host.
- A pinned installation, or one made with `CXZ_AUTO_UPDATE` off, says so and has
  no button.
- The channel, a pin and applying an update stay with
  [the host's commands](updates.md).

#### Usage collection

How the [usage analytics](managed-telemetry.md) of this installation are kept:
for how many days, and how large the queue on disk may get.

Turning collection on or off is not offered, because it is
[part of every installation](managed-telemetry.md) by design: it is the only source
of usage statistics, and what it collects stays on this installation. A `telemetry.enabled` in `settings.jsonc` that says
otherwise is named as having no effect.

- The page tells apart what `settings.jsonc` has, what the Manager was installed
  with, and what ClickHouse and the Collector run with. The latter two follow the
  Manager by themselves, and the page says so while they do not yet.
- With changes allowed, **Edit usage collection** saves both in `settings.jsonc`.
  That applies nothing: the page shows `cxz install --recreate` with this
  installation's root and image, to run on the host when no work is in progress.
- A shorter period permanently removes older usage once it is applied.

#### Devcontainer defaults

The shared Compose override and the default template, which every project's
container is made from; see [Docker](docker.md). With changes allowed they are
edited here, or from the active connection's row menu in **Settings →
Connections**.

- A save checks the files, and that they are still those that were opened, before
  it replaces them. Compose keeps its comments, and includes are resolved from
  where the file is on the host. The template is replaced as one directory.
  Running containers stay as they are.
- What the files newly give containers of the host, such as a mount or
  privileges, is listed, and saved only once you agree. It is what
  [the trust check](security.md#what-the-trust-check-sees) looks for in a
  project's own files. Agreeing is for the installation: each project is still
  asked before its container starts with them. What an image adds by its own
  metadata is not looked at here, since each project's start judges the image of
  its merged configuration.
- A Compose file that is behind a symbolic link is edited on the host.
- What the host itself would read or run is not added here: another file by
  `include` or `extends`, a variable of the host's environment, a Compose
  `provider`, and an `initializeCommand`. What is already there stays, but a
  template that runs a command is edited on the host as a whole.
- If the Manager could not be given a saved file, the page says so and **Retry**
  sends it again.
- **Use the built-in template** deletes the installation's own.

### Project containers

**Check projects** asks for each project whether it uses the default template or a
devcontainer of its own, and whether its container was made with files that have
changed since: its own, the Compose override or the template. Such a project keeps
running with the old ones until its container is
[recreated](web.md#a-projects-devcontainer-configuration), which ends what runs in
it. It needs neither `host_changes` nor the host helper. The page identifies
projects whose files could not be determined.

Behind a hub, only its administrators may use the hub's own installation. Anyone
else sees that instead of the controls. Each person's own nodes are not affected.

## Browser preferences

**Logs** is a page of its own at `/log`, not a settings topic, for browser diagnostics,
filters, JSONL download and deletion. Its rotating OPFS data is separate from
settings.json; see [browser client logs](web-client-logs.md).

The resource sidebar's **Settings** button opens settings. Topics belong to the left
panel, **General** first and **Editor** second; there are no top tabs. **Auxiliary
AI**, **Skills** and **MCP servers** belong to the Manager of the selected
connection rather than to this browser, and are not in settings.json; see
[managing skills](web.md#managing-skills) and
[managing MCP servers](web.md#managing-mcp-servers). The settings
body stays centered at a bounded reading width, with global and session editor groups stacked.
Production and the WASM sandbox use the same settings components. Editor
controls save immediately; the JSON editor saves explicitly with **Save** or
Ctrl+Enter.

Editor size sliders show clickable presets beneath the rail, with circles
marking their snap positions. The inherited
position removes the override; its tooltip shows the resolved parent value.
Use the numeric field at the final rail position for other values allowed by the
settings validator. Its value stays available while selecting presets. Pointer movement is continuous, with magnetic snapping near
presets and an animated settle on release. Keyboard arrows still select steps.

When the available width after the resource sidebar and panel reaches the shared
CSS split breakpoint, settings use the conversation layout's left column and
divider, with a **settings.json** editor in the remaining space. Below that breakpoint,
**Edit settings.json** opens the file in the same centered body area; the
**Editor** topic or **Back to settings** returns to the form. On mobile,
the topic panel sits above the body alongside the resource sidebar.

The JSON editor stays mounted when folded: resizing or moving between the form
and file preserves its draft, Monaco Undo/Redo and selection. Shrinking a wide
window while focus is inside the JSON pane keeps that pane available as the
narrow file view. Pristine JSON follows form changes immediately; a dirty draft
uses the conflict protection described below. Form and file panes scroll
independently. Leaving the settings page discards unsaved JSON edits.

The JSON pane and the session's read-only file preview both use
`ts/src/shared/editor/source-editor.tsx`, with the same Monaco options, themed background/gutter,
monospace font, line numbers, Find and scrollbar. The
pane header and footer share styles as well. Only settings JSON is editable.
Monaco loads on first display; folding keeps its model and view. External
reload/import/pristine updates replace its contents; normal typing and theme/
tab changes preserve its undo history. A JSON language worker supplies syntax
highlighting and diagnostics, with schema network requests disabled. Known
preference values still use the whole-file save validation below.

All settings live in one JSON object, stored as the complete file text under
the browser's **localStorage `settings`** key. There are no separate per-setting
storage entries. Export and import use **settings.json**. The format uses flat
dotted keys, following the [VS Code settings file](https://code.visualstudio.com/docs/configure/settings)
pattern; it is ordinary JSON, without comments. Unknown keys are retained when
editing known settings through the UI.

```json
{
  "ui.language": "en",
  "ui.theme": "dark",
  "terminal.copyOnSelect": true,
  "session.panel.hideStopped": false,
  "session.panel.projectCollapse": true,
  "editor.indentSize": 2,
  "editor.insertSpaces": true,
  "editor.tabSize": 4,
  "editor.colorPalette": "muted",
  "session.editor.tabSize": 8
}
```

Visual dimensions, palettes and breakpoints are defined in the shared CSS tokens.
Editor defaults and validation ranges are defined in
[editor-settings.ts](../ts/src/shared/settings/editor-settings.ts). The JSON above illustrates the
file shape rather than specifying current defaults.

The session panel's **More → Hide stopped sessions / Show stopped sessions** action saves
`session.panel.hideStopped` in this same file. Missing values show all sessions.
Enabled filtering hides stopped, interrupted and failed sessions, matching the
panel's inactive styling. Session state updates immediately change visibility;
the underlying session inventory, conversations, notifications and direct links
remain available. Choose **Show stopped sessions** to show these rows again. The preference
survives reload and follows the usual cross-tab settings synchronization.
Projects with no visible sessions are omitted from the session panel, including
projects whose sessions are all hidden by this filter. They remain available in
the Projects view and session creation dialog.

The panel's **More → Disable project collapse / Enable project collapse** action controls
`session.panel.projectCollapse` (default `true`). The label and chevron icon describe
the next action, matching Hide/Show stopped sessions. Turning it off expands every
project and disables project-heading activation. Turning it back on restores the
current page's previous expanded/collapsed choices. The preference survives reload
and follows cross-tab synchronization; individual collapsed choices remain local
to the current workspace view.

## Display language and lazy language packs

English is the default even when the browser prefers another language. The
**General → Appearance → Language** setting offers English and 한국어 by their native
names. Selecting a language immediately downloads its pack, then persists
`ui.language` in the same settings.json document and activates it.
`en` and `ko` are currently supported; missing values resolve to `en`, while
unsupported values fail whole-file validation. Other preferences and unknown
keys are retained. Editor controls continue to save immediately.

English source messages are bundled. `src/shared/i18n/i18n.ts` has a static allowlist of
loaders; Korean uses a separate Vite chunk via dynamic import. Requests are
deduplicated and successful packs reused for the current page. Reloading with a
saved language loads only that pack. An activation generation discards late
loads after a newer preference wins. A failed download or storage write cannot
apply a newly selected language or replace the saved file; the picker remains
available to try again. A startup/cross-tab load failure retains the active
language and offers Retry. A retry after a module evaluation failure may need
a page reload because browsers cache evaluated modules.

Saving/importing JSON prepares its requested pack before persistence too. A
pending JSON save captures its original conflict baseline and preserves edits
made while loading. Cross-tab changes load and apply the stored language without
remounting the transcript, composer, terminal or Monaco models. `html.lang`,
application labels, accessible descriptions, date formats, relative timestamps
and response durations follow the active locale. Conversations, code, chip
bodies, agent-provided questions, model IDs and settings keys are unchanged.
Backend error text and third-party editor/terminal content retain their own
language; this pack does not configure the connected OpenVSCode workbench.

To add a language, extend Locale/languages/loaders and settings validation, then
add a pack under `src/shared/i18n/locales/` that satisfies `LanguagePack`. English messages
are typed source-string keys. Translate whole messages with named placeholders;
do not translate data or concatenate reordered sentence fragments. `i18n.test.ts`
checks pack completeness and placeholder parity. `i18n-react.tsx` exposes React
subscriptions; components using translated strings subscribe so memoized rows
also update without changing keys. There is no new i18n dependency or backend
settings API. `sandbox-e2e/language.spec.ts` checks lazy fetches, persistence,
failures and editor state; production tests cover the actual gateway CSP.

## Theme and reusable controls

**General → Terminal** includes **Copy on selection**, saved immediately as the
boolean `terminal.copyOnSelect`. Missing values enable automatic copying; invalid
types fail whole-file validation. Open terminals apply changes without reconnecting.
The shared `Switch` control supports pointer, Space and Enter activation with
an accessible switch state and a disabled state. Its Storybook examples are also
available in the standalone UI package.

**General → Theme** saves `ui.theme` immediately: `light`, `dark`, or `system`.
Missing values resolve to **dark**, preserving the existing appearance; invalid
values fail whole-file validation. System follows `prefers-color-scheme` live,
including changes while the page is open. Same-origin storage changes and reload
use the saved preference. The monochrome ramp in `src/app/styles/theme.css` covers the app,
composer, cards, menus, scrollbar and fades. Native syntax palettes and both
Monaco panes adapt to the effective theme; the terminal updates in place without
reconnecting. The white Claude Spark keeps its supplied color on a dark backing
in light mode. Connected OpenVSCode retains its own appearance settings.

Frequently reused inputs have their own files:

- `packages/nox/src/components/value-menu/value-menu.tsx`: model/effort, language, theme and palette menus. The
  selected row overlays the trigger's text origin; current row, divider, then
  other choices. Native button activation, arrow keys/Home/End, Escape with
  focus restoration, outside dismissal, a bounded scrollable option list and
  automatic up/down placement are shared. A fixed portal avoids clipping in
  scrollable settings panes. Default choices display the effective value in
  muted text; explicit values have normal text. No UI library was added.
- `packages/nox/src/components/setting-slider/setting-slider.tsx`: native discrete slider with a reset position followed
  by explicit choices. Reset displays the inherited value and a reset symbol;
  keyboard Home/End/arrows work. Valid saved values outside the slider's visible
  range remain displayed until an explicit choice. Reading settings never clamps
  or rewrites the file. Choice ranges are defined in the component and validator.
- `packages/nox/src/components/segmented-control/segmented-control.tsx`: equal-width native radio cells with a sliding,
  shadow-free selection box. Tab input uses reset/effective value, Spaces and
  Tab character. Reset deletes the key; explicit false still means a real Tab.
  Arrow-key selection and browser focus traversal use native radio behavior;
  reduced motion disables the indicator animation.

## Editor scope and inheritance

| Global key            | Behavior                                                                        |
| --------------------- | ------------------------------------------------------------------------------- |
| `editor.fontFamily`   | Local CSS font list or Google Fonts selection for editor text and line numbers. |
| `editor.indentSize`   | Spaces inserted by Tab and removed by Shift+Tab.                                |
| `editor.insertSpaces` | Choose spaces or actual Tab characters.                                         |
| `editor.tabSize`      | Display width of existing Tab characters; does not rewrite text.                |
| `editor.colorPalette` | Syntax highlighting palette.                                                    |

The font control offers System monospace, Browser monospace and a custom CSS
font family list. Browser monospace uses `monospace` to respect the browser's
fixed-width font preference. System monospace keeps the application's platform
font stack. Custom families use fonts available on the device, with comma-separated
fallbacks. Google Fonts downloads only the selected family; enter its name and
choose Apply font. Applying waits for the stylesheet and representative Latin/Korean
glyphs to load, then switches the editor metrics. Other language subsets load as
needed. A failed download preserves the current font and offers a retry. Switching
selection during a download cannot apply an obsolete choice. The live preview, file
editors and task-detail editors use the global value. Conversation and Question
editors use the session value, or inherit the global value when it is absent.
Font changes preserve the current draft and editor model.

Google selections are stored as metadata in the same settings file, for example:

```json
{
  "editor.fontFamily": { "provider": "google", "family": "Roboto Mono" },
  "session.editor.fontFamily": "monospace"
}
```

The session override replaces the entire font selection, including its provider;
removing it restores global inheritance. Existing CSS string settings stay valid.
On reload or JSON edits, remote fonts load lazily while the editor keeps its prior
available font (the system stack on first load). Font CSS and binary files use the
browser's HTTP cache, never localStorage or OPFS. Selecting Google Fonts makes
requests to Google's font servers; local/system choices make none.

Each key also has a **`session.editor.*`** counterpart. Resolution is independent
for every field: explicit session value → explicit global value → default.
Explicit `false` is a value, not inheritance. Missing keys inherit; `null` is
invalid. Resetting a control deletes its key and shows the current effective
value in muted text; there are no visible Default/Inherit global prefixes. `indentSize` and `tabSize` are intentionally independent.

The session scope applies to **all session conversation editors**, including
Question Other answers. It is not a setting for one session ID. Global settings
also configure the browser's read-only Monaco file viewer. Changing settings
updates a mounted viewer in place and preserves the selected file. Lazy editor
startup uses the latest settings even if they changed while Monaco was loading.
The connected **OpenVSCode Server workbench** retains its own VS Code settings;
this browser file does not change devcontainer files or workbench preferences.

The default palette keeps the composer's subdued syntax colors. The four shared
palettes map to CSS token variables for the native composer and to named Monaco
themes for the file viewer. Highlighter language detection and Markdown sending
remain unchanged. Tab and Shift+Tab still perform one native edit with Undo/Redo
and selection preserved in conversation inputs. The settings JSON editor uses
Monaco indentation and Undo/Redo with the global editor options. Ctrl+M switches
to browser Tab focus traversal in either editor. Ctrl+Enter saves the current
Monaco buffer. Text editing never modifies preference values until saved.

## Persistence and failures

Preferences belong to the **browser origin**, survive reload/sign-out/sandbox
Reset, and are shared across its tabs. Different origins, ports and browser
profiles have independent files. Conversation drafts, paste originals and
credentials are not included. No backend settings RPC, OPFS directory, account
sync or server-side file is required. Reading defaults does not write a file.

The complete file is validated before storage or application. The size limit is
1 MiB; known editor values must match their types and ranges. Invalid JSON or a
failed/quota-denied storage write cannot replace the previously saved file or
apply unsaved preferences. An invalid file already in storage remains available
in the JSON editor for repair; the editors use defaults and form controls are
disabled until the file is repaired. A denied storage read displays an error.

The browser `storage` event updates other open tabs, including mounted editors.
Form edits read and modify the latest saved object to preserve other keys. A
dirty JSON draft stays untouched when the stored file changes; saving is blocked
until **Reload saved file**. Saving also compares the expected raw file against
storage to catch a change before its storage event arrives. Import explicitly
replaces the entire document. This is localStorage persistence, without
multi-tab transactional locking or automatic conflict merging of JSON drafts.

Implementation: `ts/src/shared/settings/editor-settings.ts` defines keys, validation, resolution
and palettes; `settings-store.ts` owns the whole-file store; `settings.ts` exposes
React subscriptions; `settings-page.tsx` provides form/file editing.
`editor-settings.test.ts` and `sandbox-e2e/settings.spec.ts` cover inheritance,
validation, persistence failures, import/export, stale drafts, cross-tab updates,
mobile navigation and live read-only Monaco configuration. The settings browser
test also checks centered reading width, the available-width split boundary,
topic navigation and JSON undo/draft retention through folding and resizing.

## Conversation input display

The session menu's fixed bottom toolbar provides 24px square **Show control
characters** and **Word wrap** toggles. They stay visible while the actions scroll, and toggling
one leaves the menu open. Left/Right and Home/End move focus between the toggles;
Escape closes the menu and restores focus to its trigger.

With the conversation input focused, **Alt+Z** toggles the same Word wrap setting
without changing the draft, selection or native Undo/Redo history. The shortcut
ignores key repeat, active IME composition and additional Ctrl/Meta/Shift
modifiers; the physical Z key also works on layouts where Alt changes its value.

`composer.showControlCharacters` defaults to `false`; `composer.wordWrap` defaults
to `true`. Both accept booleans in the existing localStorage settings document,
persist immediately, and follow cross-tab updates. Failed storage writes leave
the previous preference applied and report the error in the menu.

Markers for spaces, tabs, line endings and invisible characters are decorative.
They do not change the textarea value, selection, copied text, or sent messages.
Disabling wrapping uses native horizontal scrolling and keeps the editor mirror,
line numbers and completion-caret calculations aligned. These preferences are
separate from code-file editor settings.
