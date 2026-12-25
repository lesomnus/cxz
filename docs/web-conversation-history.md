# Web conversation history

The events a session records are the source of truth. The web transcript reads
rows derived from them, kept in the same database, so scrolling does not require downloading provider protocol
traffic or tool output. Live `Events` still delivers every native event.

`SessionService.Transcript` counts readable rows. Without a cursor it returns the
latest page; exclusive `before_seq` and `after_seq` bounds page in either
direction. These bounds are mutually exclusive. `snapshot_seq` fences both the
membership and state of rows while new records arrive. The reply includes retained
older/newer flags, the preceding user input for the pinned preview, and recent
model/quota/context metadata. Defaults and limits live in
`internal/transcripthistory/history.go` and `ts/src/features/session/model/session-history.ts`.

A tool's row stays at its original call sequence. Output, results and correlated
approval decisions update that row's status rather than inserting more transcript
rows. Matching successful turn completions attach their metrics to the original
assistant response. Commentary, questions, failures, interrupted turns and
unmatched completions remain readable. Model/effort snapshots and event times
retain their original provenance.

File operations carry structured paths, actions and recorded counts in
`ToolSummary.files`. A Codex completion can fill an initially empty change list
without moving its original row. The web shows each file with its own operation
and status, matching the TUI's display parser in `internal/toolview`: actual diff
hunks use added/removed counts, Claude Write uses supplied content lines, and
Claude Edit uses replacement spans (including the per-match qualifier).
Unreported counts stay unknown. Long file lists indicate omitted entries and
retain the complete native records for on-demand details. The browser derives
the same presentation from native live events and legacy History pages.
Summary API support requires updated runtime and forwarding components; updating
only Vite does not add file metadata to an older server's summary replies.

`SessionService.EventDetails` returns native records for a selected row. A tool
request includes its call, output, result and approval lifecycle, matched within
its run. Retention can make a previously visible row unavailable. Opening a
preview loads these records; closing or replacing it aborts an outstanding read.
Historical tool bodies do not fill the transcript cache.

A tool's records can outlive their contents: a storage limit removes the output of
old work before the fact that it was done. `EventDetails` then returns the record
with `unavailable` entries, and the preview says what was removed, how large it was
and when, rather than showing an empty output.

A session's supervisor reduces the rows as it records, beside the events in the
session's own database. Row versions preserve snapshot consistency. Ordinary updates
index only a suffix; retention and outdated projection formats rebuild the affected
session from retained original records. Upgrading the summary
format does not require recreating a project. The
manager reads the same file while a project is not running. The browser switches
to native `History` paging only when the selected runtime reports
`Unimplemented`. Its native stream resumes at the summary's snapshot fence, not
at the last visible row. Reconnects replay native updates, including results whose
historical row is anchored earlier than the cursor.

Conversation records and native subscriptions belong to the authenticated
`Connection`, rather than a mounted conversation view. Returning to a recently
viewed session uses the existing records immediately; switching sessions or
resource pages does not cancel its `Events` stream. Responses, questions, queued
messages and completion notifications continue arriving while another view is
open. Only visited conversations open streams; the shared resource inventory
continues tracking unvisited sessions.

Turn summaries are auxiliary AI results, separate from the transcript projection.
The manager observes committed completion events and schedules automatic summaries
when enabled. Its independent observation loop also processes sessions without
attached clients. Results are persisted in the manager's auxiliary store.
`AuxEvents` sends the current persisted state on subscription and pushes a new
snapshot when that state changes; reading it does not request a new summary.
Explicit one-shot generation uses `AuxRun`.

The connection's conversation entry also owns its auxiliary snapshot and stream.
Transcript and auxiliary controls share this subscription. Navigating away keeps
receiving summaries, and returning or reconnecting displays the last snapshot
until a new authoritative snapshot arrives. Auxiliary snapshots count toward the
idle cache byte budget. Viewed auxiliary controls and running auxiliary tasks
protect their entries from idle eviction. Purge, sign-out, eviction, and a changed
session identity/reset journal apply to both conversation and auxiliary data.

The cache retains row measurements and a row-relative reading anchor, not hidden
conversation DOM. Reading an older window leaves that window stable while a
separate live tail receives updates. Latest can use the cached tail; reconnects
resume from the native cursor and replay missing updates instead of loading the
initial transcript again. An empty loaded conversation is still a valid cache.

Idle entries are evicted in least-recently-used order, with both count and byte
budgets. Viewed and active conversations remain available; each conversation's
record window also has a byte limit. Limits are defined in
`features/session/model/conversation-cache.ts`. Evicted records can be fetched
again from the retained server journal. Purge deletes the entry, and sign-out
stops subscriptions and clears connection-owned records. A changed session
identity or reset journal discards the previous cached data.

Conversation history is not persisted to localStorage or sessionStorage. The
cache lasts for the current authenticated browser connection; refreshing the
page fetches history from the server again. Composer drafts and attention
cursors retain their separate tab-local persistence.

Browser cache size and DOM size are separate. The cache holds multiple pages;
virtual messages mount the visible range and an overscan buffer. Reading anchors
survive prepending history and resize. Protocol-only live records update the
stream cursor and metadata without rebuilding the transcript layout. Model
choices use the dedicated `Models` projection rather than scanning history.

The browser requests larger pages and warms history several viewports before
the loaded edge. Its authenticated in-memory cache can hold more pages than the
virtualized DOM. Prefetching follows the direction of travel to avoid fetching
and evicting opposite edges. Page, cache and prefetch limits remain in code.
Native `History` accepts a bounded `limit`; omitting it preserves the original
page size for existing TUI clients. Older runtimes may ignore this field, so the
browser continues paging until the requested sequence window is complete.

If scrolling uses `History` after `Transcript` returns `Unimplemented`, one of
the gateway, Manager or project runtime has not been updated. Updating only Vite
does not upgrade these components. On the cxz host, `cxz use @edge` switches all
managed components while retaining project containers and data; this interrupts
active agent work. Reload the browser afterward to repeat capability detection.
Occasional native `History` reads during reconnection are expected even with a
supported summary API.

`internal/transcripthistory/history_test.go` covers snapshot paging, lazy details,
identity isolation, completion metadata, backfills, retention and cancellation.
`internal/server/transcript_test.go` verifies the native journal path. Optional
`CXZ_REPLAY_EVENTS` snapshots also drive the HTTP browser fixture and
`ts/e2e/history.spec.mjs`; private recorded content is never checked into the
repository. The WASM sandbox uses the same reducer with an in-memory page adapter.
