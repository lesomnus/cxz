# History and retention

Every input, reply, tool call, approval and state change is appended to a durable
per-session **journal**. The journal is the record — the transcript you read is a
rendering of it, and holds less.

It lives in the session's own SQLite database, `conversation.db`, which that
session's supervisor appends to. The recorded events are the source of truth. The
rows the transcript is read from sit in the same file and are derived: they can be
rebuilt from the events, never the other way round. A session that predates the
database has an `events.jsonl` instead; it is converted once and not written again,
and [storage maintenance](storage-maintenance.md) removes it later.

Recovery after a crash or a container replacement is driven by the journal and the
manifests beside it, both fsynced. Being on disk does not make either a backup.

## Response settings

New normalized assistant events include an optional `response` snapshot with
`model`, `effort`, their individual sources, and a native turn ID when available.
The snapshot is written with the response in the same durable journal batch;
changing session settings never relabels previous responses. Native payloads are
preserved separately.

Claude's response-reported model takes precedence over its applied settings.
Effort comes from the applied settings captured at input delivery. If those
settings are unavailable, explicitly requested values are stored as `requested`.
Codex snapshots the resolved model and effort actually sent in `turn/start`, also
marked `requested`; steering input keeps that turn's snapshot. This distinction
does not claim the provider confirmed a requested setting. Source values are
`response`, `settings`, or `requested`.

The web transcript displays known values as `model · effort` beside the agent
logo, with their sources in the hover description. Unknown fields are omitted.
Older records are left unchanged, without reconstructing settings from nearby
events or substituting the session's current values.

Assistant events still use the same `assistant` kind for intermediate and final
text. Codex's native `commentary` / `final_answer` phase is preserved in
`response.phase`. Claude's successful `result` closes the turn and identifies its
last main-agent response; nested subagent text is excluded. Failed/interrupted
turns and explicit commentary are not promoted to successful final answers.

A successful `turn_end` now holds an immutable `response.completion_json` summary
referencing the final assistant's journal sequence as a decimal string. This
links the footer without rewriting a previously committed assistant event. Native
turn-end payloads remain unchanged. Every intermediate and final event has
`time_ms`: the time cxz received and recorded it, rather than a claimed provider
generation timestamp.

Every assistant response, including commentary and final answers, shows that
recorded timestamp below its model/effort snapshot beside the agent logo. The
compact two-line header leaves breathing room between rows, with an icon-only Copy control on the
right and a `copy` hover/focus popover. The final-response footer contains duration
and known metrics, without a repeated timestamp. Assistant timestamps use the
same relative-age labels as inputs, updating while recent and omitting the
relative label after its supported age window expires. Both assistant and input
cards separate the recorded time and relative age with a hyphen.
Duration uses Claude's `duration_ms` or Codex's `turn.durationMs` when reported;
otherwise cxz measures from actual input delivery to turn completion, excluding
queued-input wait and including tools/approval wait. The duration hover describes
its source. Unknown duration/usage is omitted.

Completed durations use the shared elapsed-time component in snapshot mode;
they do not advance after the response completes. Numeric metrics use the shared
compact-number display, with dimmed padding and stable numeric/unit slots. Hover
and accessibility descriptions retain the original value. Small cost amounts use
fractional prefixes relative to USD rather than being rounded away to zero.
Ordinary tool-call and API-turn counters omit the unit slot and stay integral;
token and cost values use compact units selected to retain precision.
API time is the agent-reported Claude result field `duration_api_ms`, forwarded
as `api_duration_ms`; it is not a measurement of web UI requests.

Claude result usage is scoped to the turn, with reported input/output/cache
counts, cost, API duration and API turns. Codex's `tokenUsage.last` is scoped to
the last model call and labeled accordingly; cumulative thread totals are not
displayed as turn usage. Cached/reasoning counts are subsets where the provider
defines them that way, and are not added to totals. Tool-call counts come from
observed journal events. Older records can use available successful turn-end
payloads and timestamps; partial history cannot invent missing values.

## One message

A single message from the agent is bounded at **16 MiB**. A reply is nothing like
that large; what reaches megabytes is an image a tool read, which comes back
base64-encoded on the same stream. The bound is there to stop a runaway stream
from filling the journal, never to trim an answer: anything under it is recorded
whole.

Past it, the bytes that did arrive are kept as the vendor record, the truncation
is reported as a diagnostic in the transcript, and the session stops reading. It
does not resume from the middle of a message it cannot parse.

## What is kept, and for how long

A session records different things, and each has a limit of its own. Going over
one takes the oldest of **that** category and nothing of another: telemetry cannot
evict the conversation it arrived with.

| Category | What it is | Default | Over it |
|---|---|---|---|
| `conversation` | What was said, questions and their answers | 64 MiB | Whole turns are removed; see below |
| `turn_metrics` | What each turn used | 8 MiB | Oldest usage reports are removed |
| `work_summary` | That a tool ran, on what, and how it ended | 16 MiB | Oldest tool runs are removed |
| `work_detail` | Tool input, output and results | 32 MiB | Contents are removed; the work stays listed |
| `work_diff` | File changes | 8 MiB | The same |
| `provider_stream` | The provider's lines, verbatim | 20 MiB | Oldest lines are removed |
| `provider_reply` | The provider's replies to cxz, verbatim | not recorded | Oldest lines are removed |
| `diagnostic` | Diagnostics, errors, update notices | 4 MiB | Oldest are removed |
| `account_limits`, `model_catalog`, `availability` | Present values | 64, 8 and 32 values | Only the newest of each is kept |
| `control` | What a restart and a repeated command need | 4096 commands | Never removed on its own |

Each category that has a size also has a limit on the number of its records. Sizes
are of the recorded contents, not of the file.

Below its limit a category keeps everything; over it, the next check brings it down
to four fifths. Checks run after completed turns and once a minute, during a turn as
well as between turns, and a large backlog is worked off in steps a few seconds
apart. The turn in flight and the one before it are never touched, and neither is an
approval nobody has answered. A session can therefore exceed a limit by what those
two turns produced.

**The contents of work go before the fact of it.** A tool's record that is over
1 KiB counts as `work_detail` or `work_diff`. When it goes, the record keeps the
command, the paths, the status and the line counts the transcript shows, and says
how large the contents were and when they were removed.

**A present value is not history.** A model catalog or an account's remaining quota
is asked for every minute. Only the newest report is kept for each run and for each
set of limits a report covers, so a weekly limit is not lost to a report that only
mentions the five-hour one.

**What two records both hold is kept once.** An answered approval loses the command
or input its tool call already holds, and the choices the provider offers with every
approval stay on the newest one only. The pieces a running command's output arrived
in are removed once the result holds all of them.

Where lines or whole records were removed, a `history_shed` record says which
category, through which sequence, and how many records and bytes in total. The search
index drops what a session no longer holds the next time it is caught up.

The limits are set for the installation, not per project or session (for sessions
from before an upgrade see [below](#the-files-format-and-going-back)): in the TUI under
Settings → What a session records, on the web under Settings → Session records, and
with [`cxz manager records`](cli.md#what-sessions-record). All
confirm a change first. A save goes to every running project at once and names each
that did not take it: a stopped one takes it when it starts, and one whose runtime is
from before these limits keeps to the two it knows until it is recreated. They
are kept under `categories` in the installation's
`history-policy.json`, which also takes what the settings do not show — the number of
records (`events`) and of present values (`keys`):

```json
{ "categories": { "work_detail": { "mib": 64 }, "provider_reply": { "storage": "disk" } } }
```

A limit that is left out is the default and `0` is unlimited. Only `provider_stream`
and `provider_reply` can be `"storage": "off"`; the present values can be
`"keep": "history"`. Any other request is refused. An edit to the file reaches running
projects at their next start or the next save.

The older settings still work. `max_mib` (default 100) scales the limits above and
never takes the conversation below 64 MiB; `raw_mib` (default 20) is the limit of
`provider_stream`; turning removal off turns off every line of the table.

**An upgrade removes nothing.** A session recorded before there were limits per
category goes on being kept by the rule it had: `raw_mib` for the provider's lines,
which are emptied oldest first, and `max_mib` for everything together, over which the
oldest completed turns go. However much of one category it holds, none of the limits
in the table is applied to it. New sessions have them from the start, and so does a
fork or an import, which is a new session; the one it was made from stays whole.

That ends when a person saves the limits in the settings. The confirmation says that
sessions from before are included and that what they hold over a limit is permanently
removed, the oldest first; it does not say how much, because finding out means
reading every one of them. The save is recorded in `history-policy.json` as
`"apply_to_existing": true` and goes for every session, also one that is upgraded
later. It is asked once and cannot be taken back. Limits written into the file by
hand, or saved by an older client, do not include sessions from before.

### The file's format, and going back

This version writes conversations in format 3. A session is brought to it when it is
next started, in one transaction: what a restart needs — settings, command receipts,
background work — moves out of the one record that every removal of turns used to
write again whole, into a table with a row for each. Interrupted, the upgrade did not
happen and the next start does it. Sessions that are not started stay as they are,
and reading, exporting and forking them works in either format. Archives have not
changed: either version imports the other's.

**An older cxz can read an upgraded session and cannot continue it.** It would not
find the receipts and settings, and so could run an answered command twice. It
refuses to start the session: versions before this one say `recorded by a newer cxz
(compat 3, this build understands 2)` in the session's `supervisor.log`, and this one
and later say which version to use. A fork made by the older version, of a session
that was upgraded, starts without the settings that were made before its oldest turn.

Until an upgraded session has been started once more, the record the upgrade rewrote
is still in the file, and with the session stopped it can be put back for an older
version:

```sql
UPDATE events SET data = (SELECT data FROM replaced r WHERE r.seq = events.seq)
  WHERE seq IN (SELECT seq FROM replaced);
UPDATE meta SET value = '2' WHERE key IN ('schema', 'compat')
  AND (EXISTS (SELECT 1 FROM replaced) OR NOT EXISTS (SELECT 1 FROM control));
DELETE FROM control WHERE EXISTS (SELECT 1 FROM replaced);
DELETE FROM replaced;
```

It changes nothing where there is nothing to put back: after the second start, or once
turns were removed. The way back is then an export made by this version, which the
older one imports as a new session.

### The client window's own limit

What one frontend holds in memory is unrelated: 10 MiB or 200 turns by default in the
TUI. Trimming it deletes nothing.

`Ctrl+.` exposes it beside the overall history budget and the vendor stream's. Server history choices are 25/50/100/250/500 MiB or
unlimited and vendor stream choices are 5/20/50/100/500 MiB, both with a
confirmation, and both apply to running projects.
Client choices are 5/10/20/50 MiB and 100/200/500/1000 turns. `cxz edit` sets the
client window directly:

```jsonc
"history": { "window_mib": 10, "window_turns": 200 }
```

### The vendor stream

The journal keeps what the provider streamed, byte for byte, beside what it meant.
That record is worth having — it is what the raw context view reads and what a
provider bug is diagnosed from — and it is also where the bytes are.

What it does **not** keep is the provider's replies to cxz's own requests: its
answers about quota, models, settings and approvals, and the results of the calls
cxz makes. cxz records what each of them says as an event of its own, and in five
measured sessions the replies themselves were 62-99% of what was left of the
stream. The quota event holds the reported limits and when they were read, and
not the rest of that reply. Nothing is left where a reply was: the session records
the policy it records under, in a `record_policy` event at the point it takes
effect, and that is what says the replies after it are not there because they were
not kept. Replies recorded before stay until the stream's budget reaches them.

**Content that is not there says why.** A record whose content was removed or was not
recorded names it, with the category the content belonged to, its size and when it
went, and one of three states: `expired` (recorded, then removed by a limit),
`not_recorded` (the policy had it off) or `volatile_lost` (held in memory only). The
web's and the TUI's tool details, `conversation_read` and the event APIs all carry
it. A provider line an older version emptied is read as `expired`, of unknown size:
that version did not write down how large it had been.

### Removing turns

Once the conversation passes its own limit, a safe idle check removes the oldest
**completed turns**, down to roughly 80% of it, leaving a versioned control
checkpoint at the last removed position. This is the only removal that waits for the
session to be idle. The checkpoint keeps the last 4096 commands' receipts; whether an
earlier command is a repeat is no longer known.

A removal deletes records but does not return pages to the filesystem, so
`conversation.db` stays at the largest size it reached.

Removal is on turn boundaries, so a conversation never loses half an exchange.
Nothing is removed while a turn is in flight.

Retention trims a journal; it never unlinks one. `cxz session erase --yes`
permanently deletes one session and its journal — see
[deleting a session](projects.md#deleting-a-session).

### The client window

The TUI loads the last 128 events and pages backwards as you scroll. The loaded
window is bounded by whichever of bytes or turns is reached first, and it slides:
scrolling back evicts the newest end, scrolling forward evicts the oldest.

Eviction stops at the turn you are looking at. When a fetched page cannot fit beside
it, the surplus page is given up rather than your place in the conversation, and the
next scroll fetches the rest. A single oversized turn is kept whole rather than
split.

Live output is the exception: it must keep the newest events whatever you are
reading.

Because the window slides, **loaded line numbers mean nothing** as a position. The
status row shows a journal coordinate instead, counted from the oldest retained
event, which only moves when the journal does.

## Compaction is not deletion

`/compact` asks the agent to summarise its own context — Claude's native compaction
or Codex's thread compaction. It requires an idle session.

The agent's context shrinks. **The cxz journal does not change.** They are different
things, and `/usage` still reads the whole journal.

## Reading it back

```sh
cxz session events ID [AFTER_SEQ]     # raw journal events
/usage                                 # tokens, cost, elapsed, from the journal
/details                               # the latest full tool input and result
```

The manager keeps no copy of the events. It reads a page straight from the session's
own database, which works while the project is not running; a Kubernetes project is
asked through its runtime instead. The transcript comes from rows the session reduced
as it recorded, so loading a conversation does not replay it.

## Searching it

```sh
cxz conversation search relay                      # the last 30 days, newest first
cxz conversation search --match fuzzy cxzweb       # a half remembered phrase
cxz conversation search --match regex "login.*failed" --ignore-case
cxz conversation search --project work --exclude scratch relay
cxz conversation search --since 2026-08-01 --until 2026-09-01 relay
cxz conversation search --continue CURSOR          # the rest of a window, or the one before it
```

**The conversation is kept apart from the log.** In this repository's own
journals, 275 MiB of events held 0.35 MiB of what was actually said — 0.13%. The
rest is the machinery's own record: the verbatim vendor stream, usage, catalogs,
approvals. So the conversation is extracted as events are recorded, into an index
beside the installation's other state, and a search is a query over that rather
than a pass over journals. Including tool calls and their output the index is
around 6% of the journals; a question is answered in milliseconds.

**One window of time at a time.** The default is the last 30 days, and the
summary prints the command for the window before it, so a question that was not
discussed recently is followed backwards instead of by reading everything.
Windows are half-open, `[since, until)`, so consecutive ones neither overlap nor
skip, and the window travels in the cursor: every page of one search asks what
the first page asked, even as new events arrive above it.

**Newest first, grouped by conversation.** A conversation is the unit — its hits
appear together, under the session they were said in — and conversations are
ordered by their newest match.

**The index is derived, and says when it is behind.** It is rebuilt from the
events this installation stores, caught up before a search answers, and seeded in
the background when it is new or was deleted. A conversation it has not reached
is reported rather than left out silently: the summary counts them, and
`--progress` names them. Nothing is authoritative except the events each
session recorded.

A session whose older events were trimmed says so beside its results. Finding
nothing in it is not evidence that nothing was said. A message longer than the
index keeps (256 KiB) is cut, and its hits say so.

Matching is `substring` by default, `regex` for RE2, or `fuzzy` — which is
matched per line, because a query's letters can be found scattered across any
paragraph and a match against a whole message would mean nothing. Substring is
filtered by the store itself; regex and fuzzy are applied to the rows it returns,
which is affordable because those rows are only the conversation. `--tools` also
searches tool calls and their arguments. `--format json` prints one object per
conversation, then the summary.

Relevance ranking is deliberately absent. It needs a text index, a text index
needs invalidating, and at this size the order a person asked for — newest first
— costs nothing to provide. The schema leaves room for one.

This is the owner's operation, not an agent's. An agent gets `conversation_search`,
which answers for one session inside its own project, over that project's journal,
and returns metadata rather than text; a search across every project is refused
on the surface a project container can reach.

## Backups

Back up the **state volumes** and your **workspace contents**.

Journals and manifests are authoritative for runtime recovery. A journal is a live
SQLite database: recent commits can still be in the `conversation.db-wal` beside
`conversation.db`, so keep the two together. The resource
database also holds project and session metadata and audit history that cannot be
rebuilt from journals — so back up all of it, not just transcripts. The
conversation index (`conversations.db`) is the one file you may lose freely: it
is derived, and it rebuilds itself from the events the sessions recorded.

**Raw journals contain your source and may contain secrets.** Do not publish them.
See [security](security.md).

## Reduced state

Some questions are about what is true now rather than what happened: the pending
approvals, the background tasks of a run, the model catalog it published, and
what was said across every conversation. Each is
one record somewhere in a journal that may hold an entire conversation, so none is
answered by reading it through. A session writes its pending approvals and background tasks,
already reduced, beside its events as it records them; the latest catalog is found
through an index over those events; and what was said is in the conversation index
above — one request, no scan.

A client that rebuilt them by reading the journal would pay for the conversation
to find a record, and over a remote link that cost is the conversation's size,
not the record's. `cxz session get`, the background overlay, the model selector
and `cxz conversation search` all read reduced state for this reason.

## What a session takes up

`cxz.SessionService/Storage` answers for one session, by walking its files when
asked rather than keeping a running total something has to remember to correct.
Three numbers, told apart by who decides that they grow:

| | what it is | who prunes it |
|---|---|---|
| `journal_bytes` | the session's own directory: its conversation database, that database's write-ahead log, the logs beside them | cxz, through the retention policy above |
| `provider_bytes` | the provider's transcripts for this session, inside its profile | nobody |
| `profile_bytes` | the rest of the profile: the agent's home, caches, temporary files | nobody |

`provider_bytes` is the one that grows without cxz deciding that it should, and
it is the number to look at before concluding that a session has to be started
over. It is the provider's own file in the provider's own shape: measured on one
installation, a single Codex rollout had reached 888.3MB for one conversation,
of which 355.2MB was every item written a second time as an `item_completed`
event beside the `response_item` that already held it, and 134.5MB was 154
compaction snapshots averaging 852KB.

The Manager reads these directly, since project state lives in its own volume.
A Kubernetes project, or an installation that still keeps state in project
volumes, is asked through its runtime instead.

This is disk usage and nothing else. For what a conversation *contains* — event
counts, text bytes, tokens, cost — see
[conversation statistics](conversation-stats.md), which is a different question
and a different number.
