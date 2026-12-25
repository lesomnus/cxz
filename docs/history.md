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

## Three independent budgets

| | Where | Default | What it bounds |
|---|---|---|---|
| **Vendor stream** | Manager | 20 MiB per session | The verbatim provider stream inside the journal |
| **Server retention** | Manager | 100 MiB per session | The journal's events, as recorded |
| **Client window** | TUI | 10 MiB or 200 turns | What one frontend holds in memory |

They are unrelated. Trimming the client window does not delete anything; exceeding
either server budget does.

The vendor stream has its own budget because it is most of a journal's bytes and
none of its conversation. One measured installation held 275 MiB of journal, of
which the verbatim stream was 194 MiB and everything that had been *said* was
0.35 MiB — about one part in eight hundred. Under a single budget those 194 MiB
are what reaches the limit, and the trim that follows removes turns: telemetry
evicting the conversation it arrived with. Shedding the stream first is what
keeps that from happening.

`Ctrl+.` exposes all three. Server history choices are 25/50/100/250/500 MiB or
unlimited and vendor stream choices are 5/20/50/100/500 MiB, both with a
confirmation, and both apply to running projects. The vendor stream has no "off":
turning retention off is one switch, and a budget large enough keeps all of it.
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

When a session's stream passes its budget, the next check **empties the oldest
payloads down to roughly 80% of it**, and says so in the journal with a
`history_shed` record. This does not wait for the session to be idle, so a long
turn does not hold it up; a large backlog is emptied in steps a few seconds apart. The events stay: a raw event with nothing in it still says
that a turn produced a stream, where a removed one would be indistinguishable
from a turn that never had one. The most recent turn is never shed — that is the
one the raw view is usually opened on — and while a turn is running, neither is
the one before it. A session can therefore exceed the budget by what those two
turns produced.

What this costs is the raw view of older turns, which stops showing those events.
What it buys is that the conversation is no longer what gets removed to make
room.

### Server retention

Once a session's journal passes the limit — after the stream has been shed, which
in practice is most of what was over it — a safe idle check removes its oldest
**completed turns**, down to roughly 80% of the budget, leaving a versioned control
checkpoint at the last removed position. Checks run after completed turns and once a
minute; a stopped session is checked when it resumes.

The limit measures the recorded events, not the file. A trim deletes events and
rebuilds the transcript rows from what is left, but it does not return pages to the
filesystem, so `conversation.db` stays at the largest size it reached.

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
