# Conversation statistics API

`cxz.SessionService/ConversationStats` is a read-only typed gRPC API, also
available through the existing Connect web transport. The web client shows it for
an account, project or session, and adds it up
[over all connections](web.md#usage-of-all-connections); `cxz account usage`
prints it [by account](cli.md#usage-by-account). It does not start an agent or generate an auxiliary AI task.

Request:
- `session`: SessionRef (UUID, alias, or runtime ID), for one session resolved by the API.
- `project`: ProjectRef, for usage associated with one project.
- `account`: AccountRef, for one account.
- Omit scope to include all retained usage on this server. Supply at most one scope.
  To add up several servers, tell them apart by the
  [installation ID](installation.md#installation-id), not by address or name.
- `from_ms`, `to_ms`: UTC half-open interval. End defaults to now; start defaults
  to 30 days before end. Maximum interval is 366 days. Negative/empty/reversed
  intervals are invalid. A zero value means default.
- `by_account`: also answer for each account. It takes no scope with it
  (`InvalidArgument`).

Response:
- `total` and ascending `days` (UTC YYYY-MM-DD; only days with events).
- Event/input-message/assistant-event/finished-turn counts.
- `conversation_bytes`: UTF-8 text bytes of input and assistant events.
- `event_content_bytes`: text plus payload bytes of all journal events. Raw and
  derived events may contain duplicate information. This is not JSONL, SQLite,
  WAL, index, attachment, memory, or provider transcript disk usage; for that
  see [what a session takes up](history.md#what-a-session-takes-up).
- Input/output/cache-read/cache-write tokens. Input excludes cache tokens:
  Codex's inclusive input count is normalized by subtracting cached input.
  Cache counters are separate and should not be added to inclusive provider
  input counts outside this API.
- `token_reported_turns`: completed turns with at least one recognized token
  counter. Missing individual counters remain zero; this is not a claim that all
  counters were reported.
- `reported_cost_usd` and `cost_reported_turns`: provider-reported amounts, not
  account billing. Cumulative cost is differenced per run (including baselines
  before the requested period); direct turn costs are summed. After a history
  gap, the first cumulative report establishes a baseline without charging its
  potentially lost history. A cumulative counter reset starts at its new value.
  Zero cost with zero reported turns means unknown, not free. No model price
  table or unreported cost estimate is invented.
- Per-session canonical UUID and coverage. `complete` is always false: see
  below. It never asserts complete provider token reporting or account billing.
- With `by_account`, `by_account` again, and `accounts`: each with its `account`,
  `total` and `days`, the same as asking for that account alone. See
  [below](#every-account-in-one-call).

### Every account in one call

- Every registered account is there, one without usage with zeros. An account
  that is not registered here any more has only its `id`. Usage that was recorded
  without an account has no `id`.
- Those with usage come first, and each part is by alias and then by id. At most
  256 are listed; `accounts_omitted` says how many are not. `total` and the top
  level `days` are of all of them either way.
- A Manager from before this ignores the field and answers without `by_account`,
  which is not an answer without accounts. The clients then list the accounts and
  ask for each by itself.

## One account over several servers

No server adds them up. A client asks each for `by_account` over one interval and
adds `total` and, by their date, `days`. `cxz account usage --all-connections` and
the web's report go by these rules:

- Accounts are one only if [a hub keeps them](accounts.md#accounts-kept-at-a-hub),
  by their `id` and agent, and for Codex the backend. The same alias or profile key on two servers
  says nothing: a key defaults to the alias.
- A key that the hub made, `hub-` and 32 hex digits, shows that by itself. An
  account that the hub took over from a node still has the node's key, so the hub
  says which it keeps, in `kept_accounts` of
  [`GET /hub/nodes`](plans/hub.md#managing-them).
- Two logins pinned to different provider accounts are not added up, even so.
- An installation counts once, by its installation ID.
- A server that has the account, or may, and gave no usage for it makes the
  account **incomplete**, as "2 of 3 nodes". It is never only a smaller number.
  What the hub does not keep on a server is not expected there.

## Managed analytics

Every installed Manager collects usage into its private ClickHouse store, and
statistics are answered from it alone. See [managed telemetry](managed-telemetry.md) for the data path, settings,
security, deployment and retention.

- Metrics survive display-history pruning and are retained for the configured
  rolling period (90 days by default). Existing history is not backfilled.
- Each point carries the session's account when it was produced. A session
  whose account is switched keeps its earlier usage under the earlier account.
- Stream metadata is summed at durable turn/state boundaries; its events/bytes
  are attributed to the flush day. Native metrics use their export timestamp.
- Native cumulative counters include the baseline before the requested range;
  resets start at the new value. Delta points are summed. Identical retries are
  deduplicated. Input excludes cache; overlapping reasoning/total counters are
  not added again. Auxiliary usage is attributed to its actual selected account
  and parent project/session.
- Collection is best effort: old running agents, native export delay, bounded
  queues and retention can leave gaps. `complete` is always false. Session
  coverage carries canonical UUIDs; aliases and sequence fences are not part of
  the reply. A native token/cost series can establish that at
  least one turn reported a value when a Supervisor reporting counter is missing;
  reporting counts are therefore partial, not a billing reconciliation.
- Erased sessions are excluded even if an old queued batch arrives later.
  Stopping a session preserves usage until erasure or TTL.
- Queries are bounded to 15 seconds, 256 MiB query memory and 8 MiB of results.
  Database failures propagate as errors. Narrow scope/time when a query exceeds limits.

## When telemetry is unavailable

There is one source of usage: the managed telemetry store. Conversation history
is never scanned to recompute it, so two paths cannot disagree about what a
session or account spent.

A Manager without the store -- a source binary or `cxz manager serve` without the
packaged Collector, one still bringing the store up after starting, or one whose
store setup failed -- answers `Unavailable` for every scope. Usage produced
while the store could not accept it is missing, not reconstructed later. Scope
and argument validation (`InvalidArgument`, `NotFound`) still happen first.
