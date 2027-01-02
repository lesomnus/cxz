# The TUI

[`cxz chat SESSION`](cli.md#one-conversation) opens the TUI: the conversation of one
session, at its end or, with `--at SEQ`, at an event in it. `cxz --session SESSION`
does the same. There is no screen to choose a session on: `cxz` with no subcommand
prints the [list](cli.md#listing-sessions) and exits, and to have several
conversations open, run `cxz chat` in several terminals or tmux panes. What the
screens of older versions did is [below](#what-moved-where).

Everything here is local rendering and input. The agent, its history and its
pending requests live on the server, so detaching changes nothing about the
conversation and two frontends can watch the same session.

Needs at least 40 × 14 cells. Follows terminal resizes.

## Keys

| | |
|---|---|
| `Ctrl+S` | Send |
| `Enter`, `Alt+Enter`, `Ctrl+J` | Newline |
| `Ctrl+Enter` | Send, where the terminal can distinguish it |
| `Ctrl+F` | Find in this conversation |
| `Ctrl+X` | Clear the draft; with nothing to clear, take back the message waiting to be sent |
| `Tab` / `Shift+Tab` | Indent/outdent; active completions and visible approval/error focus take priority |
| `Alt+↑` / `Alt+↓` | Move current or selected logical lines |
| `Alt+D` | Duplicate selection/current line; with multiple cursors, duplicate affected line blocks |
| `Ctrl+Z` / `Ctrl+Y` | Undo / redo edits, including all cursor positions |
| `Alt+click` | Add a composer cursor (clicking an existing cursor promotes it) |
| `Ctrl+Alt+↑` / `Ctrl+Alt+↓` | Add a cursor on the adjacent visual row |
| Double / triple click | Select word / logical line; drag to extend |
| `F4` | Interrupt the turn |
| `Esc` twice within 3s | Confirm the interruption |
| `Ctrl+R` | Resume a stopped session; the status row says `resuming…` until the request finishes |
| `Ctrl+C` | Copy the selection, a focused tool's contents, or a report |
| `F6` | Between a question and the conversation; the answers begun are kept |
| `F9` | Start or stop a [diagnostic recording](#notices-alerts-and-recordings) |
| `Ctrl+D` | Leave; the agent keeps running and an [unsent draft](#unsent-drafts) is kept |
| `PgUp` `PgDn`, wheel | Scroll |
| `Ctrl+Home` / `Ctrl+End` | First line / follow the latest |
| `Home` / `End` | Start / end of the row you can see; again steps to the next row |
| `Shift` + arrows | Select by character or row |
| `Shift` + `Home` / `End` | Select to the start / end of the visible row |
| `Ctrl+Shift+←` / `→` | Select by word |

The composer grows to twelve rows — or a third of a short screen — and then
holds; past that a bar on its right edge shows where in the draft you are, and
the wheel over the composer moves through it without moving the cursor or
selection. Typing returns to the cursor. Tab uses four-column space-based stops;
Enter, Alt+Enter and Ctrl+J repeat leading indentation. Pasted text is not
automatically indented. The bar's column is reserved
whether or not a bar is in it, so adding a line never rewraps what is already
written.

Paste never submits, however it arrives.

### Unsent drafts

Each session has a draft of its own. What is in it when you leave, by `Ctrl+D` or by
the terminal closing, is there the next time you open that session on this computer.
Pasted text and finished uploads come with it. It is forgotten once it is sent or
cleared, when the session is erased from this computer, or after 90 days.

Drafts are files under `drafts` in the client's state directory, readable by you
only. They are never sent to the server, so another computer does not have them. The
body of a `/@redact` secret is not written: its chip is left out and you are told so
when the draft comes back, as with an upload that had not finished. A secret typed as
ordinary text is kept like any other text. Answers begun in a question dialog are not
kept. With two TUIs open on one session, the one left last decides.

On Unix, `Ctrl+Enter` needs a terminal that emits CSI-u or xterm modified-Enter
sequences. Where it does not, `Enter` and `Ctrl+Enter` are the same byte — use
`Ctrl+S`. Windows reads console modifier flags directly and does not have this
problem.

## Sending while the agent works

`Ctrl+S` during a turn does not bounce. cxz takes the message and holds it, and
the row above the composer says it is waiting; it reaches the agent at the first
moment that agent can take one. Claude takes it when its turn ends. Codex takes
it into the turn already running, at its next step, so it usually lands within
seconds.

One message waits at a time. A second is refused and comes straight back to the
composer, so nothing you typed is lost. `Ctrl+X` with an empty composer takes
the waiting one back and returns it to the composer as well.

The message is the session's, not this window's: another frontend on the same
session shows the same one waiting, and detaching does not lose it. Interrupting
drops it — you interrupted to change direction — and says so rather than
delivering it the moment the turn stops.

It is not in the conversation until the agent has it. That is also where the
journal records it, so reading the transcript later shows the message where the
agent actually saw it rather than where it was typed.

If cxz cannot confirm that the agent received a message, an answer or an
interrupt, it says so and does not send it again. A message comes back to the
composer, without the secrets of its `/@redact` chips, and a request stays as
long as the session still waits for it. Check the conversation before sending
again: the agent may have it.

## Slash commands

Typing `@` shows a grid of other session aliases in the current project.
Type to filter; arrow keys select, Enter/Tab insert, and Esc closes. Mouse hover,
click and wheel work too. The selected session's title and agent appear below
the grid. Completion only inserts text; it never sends the message.

Typing `/` overlays fuzzy-matched hints above the composer: arrows select, `Tab`
completes, `Esc` dismisses.

| | |
|---|---|
| `/help` | Shortcut help, locally, without prompting the agent |
| `/view` | Select tool rows with `↑` `↓`; `Enter` opens a preview |
| `/background` | The current run's background tasks: status, summaries and output paths |
| `/details` | The latest full tool input and result |
| `/approval` | The selected request's complete payload |
| `/answer` | Reopen the pending question dialog |
| `/usage` | Tokens, cost and elapsed time from the whole journal |
| `/context` | The agent's own context report |
| `/title`, `/title set TITLE` | Generate the session title, or set it yourself |
| `/paste` | Preview the draft's pasted text, or attach it as a file |
| `/@redact` | Insert a secret chip inside your message |
| `/download PATH` | Save a container file to this machine's Downloads folder; `--cancel` stops it |
| `/terminal` | Open the container shell below the conversation, or fold it |
| `/compact` | Native compaction; needs an idle session, keeps the cxz journal |
| `/permission full`, `/permission ask` | Saved approval policy |
| `/restart`, `/stop` | Restart or terminate this session's agent |
| `/record`, `/record status` | Start or stop a diagnostic recording; its status and path |
| `/summary`, `/suggest` | Auxiliary AI result and next-message suggestion |
| `/model`, `/effort` | Provider catalog; `Alt+R` asks the provider again |

### What the model selector shows

`/model` and `/effort` open a selector over the **capability record** this run
published: the catalog the agent reported, what cxz asked it to use, and — where
the provider reports it — what it confirmed is applied. The record is served by
the manager in one request; the selector does not read the conversation to find
it, and `/model` followed by `/effort` asks once.

Under the title it says where the answer came from, how old it is, and whether
the provider confirmed the applied value. That last part matters: Claude reads
its settings back, Codex reports none, so for Codex the selector shows what was
requested and labels it `applied value not confirmed by the provider`.

`Alt+R` asks the agent again, which is the only way to learn that a provider
changed something by itself — a fallback to a smaller model after a limit, for
example. It needs an idle session, does not wait for the answer, and the selector
updates when the new record is published.

## Reading a conversation

The first two columns are an indicator gutter; everything else is indented. Agent
replies begin with `• CLAUDE` or `• CODEX` there.

Your own messages carry a local timestamp instead of a `YOU` label, on a shaded
background. Reply text is plain; only the speaker badge keeps the agent's colour.

Assistant text is rendered as CommonMark/GFM when it actually contains Markdown
structure, and left alone when it does not — neither provider marks its text as
Markdown, so the detection is a heuristic. HTML is not rendered, images are not
fetched, escape sequences are stripped. Code blocks get syntax highlighting, a
shaded background and a copy button; copies preserve the original code rather than
the screen wrapping.

State changes do not accumulate in the transcript. Only `working` animates a
spinner; `idle` is silent, and stopping, failing or interrupting shows up in the
notice row. All of it stays in the journal regardless.

Every spinner turns at the same rate but starts from its own phase, so two of them
read as two things working rather than one animation. The bright green marks where the keyboard is; while the terminal
window itself is blurred it steps back to the quiet green, since the keyboard is
then not in cxz at all. A spinner stays bright either way — the work continues
in a window you are not looking at — and the composer cursor holds still instead
of blinking.

A finished turn ends in a dim metrics footer: duration, cost, then tokens with
`↑` input, `↓` output, `↺` cache read, `⊕` cache write, `∑` total. Missing values
are omitted rather than guessed. Costs below ten cents switch to `¢`. Claude
cumulative cost is counted once per run, not re-added per turn; Codex metrics are
per-turn. This is measured usage, not your bill.

## Tool activity

A tool call and its result share one row, and the marker changes in place:

| | |
|---|---|
| `○` | Requested or queued |
| `•` | Running |
| `✓` | Completed |
| `×` | Failed, denied, cancelled, stopped or interrupted |
| `▫` | A background job that ended without saying how it went |

`•` requires evidence — an approval, or the provider saying so. A Claude request
on its own does not imply execution, so the row stays `○` until something
confirms it.

File edits show paths and change counts, never file bodies: green `+N`, red `-N`.
`/match` means a replacement span per occurrence, not a file-wide total. Shell
calls show a compact command line; the first two wrapped lines appear inline and
the rest is in `/details`, which has Input and Output tabs with independent scroll.

## Scrolling and history

The TUI loads the last 128 events first and pages backwards as you scroll. New
output never pulls you away from where you are reading. If your latest prompt has
scrolled off the top, up to two of its lines stay pinned over the top edge.
Clicking those pinned lines scrolls back to that message.

The status row while scrolling shows a journal coordinate — `5,842/9,284`, counted
from the oldest retained event — not loaded line numbers. The loaded window slides
as you page, so row numbers say nothing about where you are; the coordinate only
moves when the journal does.

`Ctrl+End` returns to following. See [history and retention](history.md) for the
window's size and what evicts from it.

## Finding what was said

`Ctrl+F` opens a bar over the top of the transcript and searches **this
conversation**. Results arrive as you type — debounced by 300 ms, so a word is
one search and not six — and the transcript jumps to the newest match. `Enter`
walks the older ones, `Shift+Tab` goes back, and it wraps rather than making you
retype. The bar counts them: `3/17`.

Matches on screen are painted as you type, without waiting for the count: the
match the transcript is on wears the bright green that marks where the keyboard
is everywhere else, and the others wear the quiet one. Painting happens on the
rows about to be drawn, so typing in the bar costs a screen rather than a
re-render of the loaded window.

`Esc` closes.

To search every conversation, or one project's, use
[`cxz conversation search`](cli.md#conversation-search) or the web's Search page.
Each result has the session and a sequence, and `cxz chat --at SEQ SESSION` opens the
conversation there.

Tool calls and their arguments are searched too. Answers come from the
installation's conversation index, which is kept current as events are recorded;
a conversation it has not caught up with is counted in the bar rather than left
out of the answer silently. See [searching it](history.md#searching-it) for what
the index holds.

## Status bar

Left: the model the agent is running, and its reasoning level once the provider
confirms one — `opus-4-6 · high`. Before any confirmation it is the model the
session was created with, with no effort shown rather than a guessed one.

Permission mode is not here. It is a policy saved on the server and read back,
not something that changes while you type; `/permission` reports it.

Right: provider-reported **remaining** account quota — percentage, an eight-cell
bar, the window label and a reset countdown. Bars colour only as quota drops: pastel
peach at 50%, coral at 30%, pink-red at 15%.

A `~` prefix means the snapshot is old. Expired windows show `refresh` rather than
assuming they reset to full. When there is no quota at all you get `quota waiting`,
`unsupported`, `unavailable` or `error`, and `/usage` explains which.

Quota comes from the already-authenticated agent process — Codex rate-limit RPCs,
Claude's experimental usage events — refreshed at startup, after turns and every
minute. An agent version that does not support it degrades without failing turns.

## Attaching host files

Type a backtick then `!`, then paste or drop a host path:

```
Compare `!/home/me/report.pdf` with this result.
```

After a short pause, or a closing backtick, a valid path becomes a chip with an
upload bar and size. **Host** means the machine running the client; an ordinary
backtick path browses the container instead. Bare paths are never attached
automatically.

Attachments are stored by the daemon in a content-addressed store with per-session
namespaces, exposed to the project through a read-only mount. Projects created
before this existed need recreating to get the mount.

## Notices, alerts and recordings

A notice row sits above the composer. On opening it says which conversation this is:
the session's alias and title, its project and its connection. Click one to copy its full text, including
lines truncated on screen.

The TUI plays a sound when its session finishes a turn or needs attention. Other
sessions are heard where they are open, or in the web. Startup history and automatically approved
requests are silent. Bundled WAV files play through `afplay`, `paplay`/`aplay` or
PowerShell; SSH sessions use the terminal bell. Failures fall back to the bell with
a three-second timeout. Whether the bell is audible is your terminal's business,
and a muted OS cannot be detected.

`F9` or `/record` starts a diagnostic recording — a red
`⬤ REC` appears above the composer. It covers one run
of the TUI. See [development](development.md#diagnostic-recordings) for what it
contains; typed text and conversation content are excluded.

Conversation text supports double-click word selection and drag selection. Ctrl+C copies the selected text without the assistant response's two-column display indent; indentation inside code blocks is preserved. Selection currently copies rendered text, including visual line wraps, rather than Markdown source.

### Multiple composer cursors

Typing, paste, newline, deletion and Shift-selection apply at every cursor.
Overlapping selections merge; one Undo restores the entire edit and cursor set.
Indentation acts on each affected logical line once. With multiple empty cursors,
Ctrl+C/Ctrl+X copy/cut distinct logical lines; mixed selections copy/cut only the
selected fragments. Ordinary paste repeats the same text at each cursor.
Large pastes retain the shared payload behind a chip at each insertion site;
chip deletion, expansion and Undo do not discard the cached payload.

Escape first keeps only the primary range, then clears it on another press.
A plain click/drag starts one selection. Wheel scrolling and resize retain cursor
positions; sending resets them. Ctrl+S sends the complete
draft once, and Ctrl+D still leaves. Terminal/OS interception can prevent an
Alt-modified gesture from reaching cxz.

Session mentions, paths, slash commands and inline-command hints are single-target
and stay hidden while multiple cursors are active. Escape returns to one cursor
before using them. AI suggestions retain their existing empty-draft behavior.

## Updates while a conversation is open

A new release is downloaded in the background and a notice says so. It is never
applied to an open conversation: the next `cxz chat` starts on it, before anything is
on the screen. If it cannot be installed, `cxz` says why and opens the conversation on
the version you have. [`cxz use`](updates.md) is different: it restarts the
conversations open on this computer.

## What moved where

Older versions opened a full-screen project and session list, with settings, accounts,
memory and search screens behind it. Those screens are gone. In a
conversation, `Ctrl+Q`, `Ctrl+N`, `F2`, `Ctrl+.` and `Ctrl+Shift+F`, and the commands
`/settings`, `/memory` and `/logs`, only answer with where to go; nothing is sent to
the agent.

| Was | In a shell | On the web |
|---|---|---|
| Project and session list, `Ctrl+Q` | `cxz session ls`, `cxz project ls`; `cxz chat SESSION` opens one, with [fzf](cli.md#one-conversation) as a picker | Session panel, Projects |
| Sessions of several connections in one list | `cxz session ls --all-connections` | Session panel |
| Back and forward between visited sessions, `Alt+←` `Alt+→` | A terminal or tmux pane for each `cxz chat` | Browser history |
| Unread and background marks, sounds of other sessions | `cxz session ls` shows who waits (**ATTENTION**) and what was active last | Session panel, tab badge, sounds |
| New session, `n`, `Ctrl+N`, **+** beside a project | `cxz session new --account ACCOUNT WORKSPACE`, then `cxz chat` | New session |
| Rename a session, `r` | `cxz session rename SESSION ALIAS`; the title is `cxz ai title --text TITLE SESSION` or `/title set` | Session details |
| Project title, `F2` | `cxz project set --name NAME PROJECT` | Project page |
| Stop a session, `s` | `cxz session stop SESSION`, or `/stop` in it | Session menu |
| Erase a session, `Ctrl+X` twice | `cxz session erase --yes SESSION` | Session menu |
| Find in a project or everywhere, `Ctrl+Shift+F` | `cxz conversation search`, then `cxz chat --at SEQ SESSION` | Search |
| Accounts, `a`: list, add, log in | `cxz account ls`, `add`, `login`; on another machine see [accounts](accounts.md#on-another-machine) | Accounts |
| Settings, `Ctrl+.`: AI tasks | `cxz ai list`, `login`, `models`, `set`, `disable` | Auxiliary AI |
| Settings: MCP servers | `cxz mcp list`, `add`, `enable`, `disable`, `inherit` | Settings, MCP servers |
| Settings: versions and updates | `cxz version`, `cxz use`, `cxz self-update status`, `enable`, `disable`; the manager's with `--server` on its host | Settings, Installation, read only |
| Settings: Docker engine and build cache | `cxz docker status`, `up`, `down`, `prune` | Settings, Installation |
| Settings: what a session records, history budgets | `cxz manager records ls`, `set` | Settings, Session records: limits per kind |
| Settings: client scroll window | `history` in `settings.jsonc`, with [`cxz edit`](history.md#the-client-windows-own-limit) | Not used there |
| Settings: diagnostic recording button | `F9` or `/record` in the conversation | None |
| Shared memory, `/memory` | None | Memory |
| Original agent files, `m`; copying them to another session; a session started from a memory document | None | None; [Fork](web-parity.md#resource-views) continues a whole conversation in a new session |
| `/logs`, `/logs project` | `cxz session logs SESSION`, with `--project` for the project's; `cxz project logs PROJECT` for provisioning | None |
| Help with `?` | `cxz --help`; `/help` in the conversation | |

**On Windows** the client has `session ls`, `chat`, `ai` (but `login`), `mcp`,
`connection`, `hub`, `edit`, `self-update` and `use` of these. The other commands need
the CLI on Linux, or use the web. The login of the auxiliary AI is not offered from
Windows: run `cxz ai login` on Linux, or log in on the web.
