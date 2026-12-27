package conversation

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/internal/projectid"
)

var runtimeID = regexp.MustCompile(`^[a-f0-9]{24}$`)

type continuation struct {
	Version   int    `json:"v"`
	Operation string `json:"op"`
	Query     Query  `json:"q"`
	Last      uint64 `json:"last"`
}

func (s *Store) resolve(ctx context.Context, handle string) (Session, error) {
	if handle == "" || strings.HasPrefix(handle, "@") {
		return Session{}, fmt.Errorf("session alias or UUID required, without @")
	}
	items, err := s.Registry(ctx)
	if err != nil {
		return Session{}, err
	}
	var matches []Session
	for _, v := range items {
		if projectid.Same(v.ProjectID, s.Project) && (v.ID == handle || v.Alias == handle) {
			matches = append(matches, v)
		}
	}
	if len(matches) != 1 {
		return Session{}, fmt.Errorf("session not found or ambiguous in this project")
	}
	if !runtimeID.MatchString(matches[0].RuntimeID) {
		return Session{}, fmt.Errorf("invalid runtime identity")
	}
	return matches[0], nil
}

// MaxRecordBytes bounds one committed record. A record this large is a tool
// result that ran away rather than something anybody wrote, and holding it to
// answer a page would cost more memory than the page is worth. Exceeding it is
// not a failure of the read: the record is skipped and named.
const MaxRecordBytes = 32 << 20

// MaxScanBytes bounds the stored event bytes a query will walk.
const MaxScanBytes = 256 << 20

type unreadable struct {
	Seq   uint64
	Bytes int
}

func (s *Store) readEvents(ctx context.Context, v Session) ([]core.Event, []unreadable, error) {
	root, err := os.OpenRoot(s.Root)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	dir := filepath.Join("sessions", v.RuntimeID)
	b, err := root.ReadFile(filepath.Join(dir, "session.json"))
	if err != nil {
		return nil, nil, err
	}
	var manifest core.Session
	if json.Unmarshal(b, &manifest) != nil || manifest.ID != v.RuntimeID || !projectid.Same(manifest.ProjectID, s.Project) {
		return nil, nil, fmt.Errorf("session manifest outside project scope")
	}
	return s.readDatabase(ctx, root, dir, v.RuntimeID)
}

// A known session that never started has no store. Report that separately
// from a query that found no matching events.
var errNoHistory = errors.New("no conversation history")

const noHistoryMessage = "No conversation store exists for this session, so nothing was searched. This is expected if it never started."

func details(v Session, events []core.Event, skipped []unreadable, now time.Time) Reply {
	r := Reply{Session: v, ObservedAt: now}
	for _, e := range events {
		r.SnapshotSeq = e.Seq
		t := time.UnixMilli(e.TimeMS).UTC()
		r.LastActivity = &t
		if e.Kind == core.HistoryCheckpointKind {
			r.TrimmedThrough = max(r.TrimmedThrough, e.Seq)
			continue
		}
		r.TrimmedThrough = max(r.TrimmedThrough, core.HistoryFloor(e.Kind, e.Payload))
		if r.FirstSeq == 0 {
			r.FirstSeq = e.Seq
			r.FirstTime = &t
		}
	}
	for _, record := range skipped {
		r.SnapshotSeq = max(r.SnapshotSeq, record.Seq)
	}
	r.HistoryTruncated = r.TrimmedThrough > 0
	return r
}
func (s *Store) Lookup(ctx context.Context, handle string) (Reply, error) {
	v, err := s.resolve(ctx, handle)
	if err != nil {
		return Reply{}, err
	}
	events, skipped, err := s.readEvents(ctx, v)
	if err != nil && !errors.Is(err, errNoHistory) {
		return Reply{}, err
	}
	r := details(v, events, skipped, s.now())
	if err != nil {
		r.Message = noHistoryMessage
	}
	noteUnreadable(&r, skipped)
	return r, nil
}
func normalize(q *Query, now time.Time) error {
	if q.View == "" {
		q.View = "conversation"
	}
	if q.View != "conversation" && q.View != "raw" {
		return fmt.Errorf("view must be conversation or raw")
	}
	if q.Match == "" {
		q.Match = "substring"
	}
	if q.Match != "substring" && q.Match != "regex" {
		return fmt.Errorf("match must be substring or regex")
	}
	if len(q.Query) > 4096 || len(q.Seqs) > 500 {
		return fmt.Errorf("query or seqs exceeds limit")
	}
	if q.Limit == 0 {
		q.Limit = 50
	}
	if q.Limit < 1 || q.Limit > 500 {
		return fmt.Errorf("limit must be 1..500")
	}
	if q.Tail < 0 || q.Tail > 500 {
		return fmt.Errorf("tail must be 0..500")
	}
	if q.Before < 0 || q.Before > 100 || q.After < 0 || q.After > 100 {
		return fmt.Errorf("before/after must be 0..100")
	}
	if (q.Before > 0 || q.After > 0) && len(q.Seqs) == 0 {
		return fmt.Errorf("before/after requires seqs")
	}
	if q.LineStart < 0 || q.LineEnd < 0 || (q.LineEnd > 0 && q.LineEnd < q.LineStart) {
		return fmt.Errorf("invalid line range")
	}
	if (q.LineStart > 0 || q.LineEnd > 0) && (len(q.Seqs) != 1 || q.View != "conversation" || q.Before > 0 || q.After > 0) {
		return fmt.Errorf("line range requires exactly one seq, conversation view and no context expansion")
	}
	if q.Around != "" {
		if q.Since != "" || q.Until != "" {
			return fmt.Errorf("around cannot be combined with since/until")
		}
		t, err := time.Parse(time.RFC3339Nano, q.Around)
		if strings.HasSuffix(q.Around, " ago") {
			var d time.Duration
			d, err = time.ParseDuration(strings.TrimSuffix(q.Around, " ago"))
			if err == nil && d < 0 {
				err = fmt.Errorf("negative relative duration")
			}
			t = now.Add(-d)
		}
		if err != nil {
			return fmt.Errorf("around must be RFC3339 or a duration such as 5m ago")
		}
		window := 2 * time.Minute
		if q.Window != "" {
			window, err = time.ParseDuration(q.Window)
			if err != nil {
				return err
			}
		}
		if window <= 0 || window > 24*time.Hour {
			return fmt.Errorf("window must be positive and at most 24h")
		}
		q.Since = t.Add(-window).Format(time.RFC3339Nano)
		q.Until = t.Add(window).Format(time.RFC3339Nano)
		q.Around = ""
		q.Window = ""
	} else if q.Window != "" {
		return fmt.Errorf("window requires around")
	}
	var lo, hi time.Time
	var err error
	if q.Since != "" {
		lo, err = time.Parse(time.RFC3339Nano, q.Since)
		if err != nil {
			return fmt.Errorf("invalid since timestamp")
		}
	}
	if q.Until != "" {
		hi, err = time.Parse(time.RFC3339Nano, q.Until)
		if err != nil {
			return fmt.Errorf("invalid until timestamp")
		}
	}
	if !lo.IsZero() && !hi.IsZero() && !lo.Before(hi) {
		return fmt.Errorf("since must precede until")
	}
	return nil
}
func rendered(e core.Event, q Query) (Event, bool) {
	v := Event{Seq: e.Seq, Time: time.UnixMilli(e.TimeMS).UTC(), Kind: e.Kind, Unavailable: unavailable(e)}
	if q.View == "raw" {
		if e.Kind != "raw" || len(e.Raw) == 0 {
			return Event{}, false
		}
		if json.Valid(e.Raw) {
			v.Raw = json.RawMessage(e.Raw)
		} else {
			v.RawBase64 = e.Raw
		}
		return v, true
	}
	switch e.Kind {
	case "input", "assistant":
		v.Text = e.Text
	case "tool_call", "tool_output", "tool_result":
		if !q.IncludeTools {
			return Event{}, false
		}
		v.Text = e.Text
		v.Payload = e.Payload
		v.RequestID = e.RequestID
	default:
		return Event{}, false
	}
	return v, true
}
func unavailable(e core.Event) (out []Unavailable) {
	for _, m := range e.Missing {
		v := Unavailable{Seq: e.Seq, Category: m.Category, Field: m.Field, State: m.State, Bytes: m.Bytes}
		if m.AtMS != 0 {
			at := time.UnixMilli(m.AtMS).UTC()
			v.RemovedAt = &at
		}
		out = append(out, v)
	}
	return out
}

// noteRecording says what the raw view lacks for a reason the records state: the
// provider's lines the policy did not record, and the ones since removed. A
// search that finds nothing would otherwise read as nothing having happened.
func noteRecording(r *Reply, q Query, events []core.Event) {
	if q.View != "raw" {
		return
	}
	var since [2]uint64
	var removed int
	var through uint64
	for _, e := range events {
		if e.Seq > r.SnapshotSeq {
			break
		}
		var shed core.HistoryBoundary
		if e.Kind == core.HistoryShedKind && json.Unmarshal(e.Payload, &shed) == nil && strings.HasPrefix(shed.Category, "provider_") {
			removed, through = removed+shed.Records, max(through, shed.Through)
		}
		var applied historypolicy.Applied
		if e.Kind != historypolicy.AppliedKind || json.Unmarshal(e.Payload, &applied) != nil {
			continue
		}
		for i, c := range []historypolicy.Category{historypolicy.CategoryProviderStream, historypolicy.CategoryProviderReply} {
			switch off := applied.Storage(c) == historypolicy.StorageOff; {
			case !off:
				since[i] = 0
			case since[i] == 0:
				since[i] = e.Seq
			}
		}
	}
	for i, what := range []string{"The provider's stream", "The provider's replies to cxz's own requests"} {
		if since[i] != 0 {
			note(r, fmt.Sprintf("%s after seq %d was not recorded: the history policy has it off.", what, since[i]))
		}
	}
	if removed > 0 {
		note(r, fmt.Sprintf("%d provider lines through seq %d were removed by a storage limit.", removed, through))
	}
}

func note(r *Reply, text string) {
	if r.Message != "" {
		r.Message += " "
	}
	r.Message += text
}

func cursor(q Query, op string, last uint64) string {
	q.Cursor = ""
	q.Output = ""
	q.MaxBytes = 0
	b, _ := json.Marshal(continuation{1, op, q, last})
	return base64.RawURLEncoding.EncodeToString(b)
}
func (s *Store) Search(ctx context.Context, q Query) (Reply, error) { return s.run(ctx, q, true) }
func (s *Store) Read(ctx context.Context, q Query) (Reply, error)   { return s.run(ctx, q, false) }
func (s *Store) run(ctx context.Context, q Query, search bool) (Reply, error) {
	op := "read"
	if search {
		op = "search"
	}
	var last uint64
	continued := q.Cursor != ""
	if continued {
		if len(q.Cursor) > 32768 {
			return Reply{}, fmt.Errorf("cursor too large")
		}
		b, err := base64.RawURLEncoding.DecodeString(q.Cursor)
		var c continuation
		if err != nil || json.Unmarshal(b, &c) != nil || c.Version != 1 || c.Operation != op || c.Query.Cursor != "" || c.Query.SnapshotSeq == nil {
			return Reply{}, fmt.Errorf("invalid %s cursor", op)
		}
		if q.Session != "" && q.Session != c.Query.Session {
			return Reply{}, fmt.Errorf("cursor belongs to a different session; use its UUID")
		}
		c.Query.Output = q.Output
		c.Query.MaxBytes = q.MaxBytes
		if q.Limit != 0 {
			c.Query.Limit = q.Limit
		}
		q = c.Query
		last = c.Last
	}
	now := s.now()
	if err := normalize(&q, now); err != nil {
		return Reply{}, err
	}
	if q.Output == "" {
		q.Output = "inline"
	}
	if q.Output != "inline" && q.Output != "file" {
		return Reply{}, fmt.Errorf("output must be inline or file")
	}
	if search && q.Output != "inline" {
		return Reply{}, fmt.Errorf("search returns metadata only; use conversation_read for file output")
	}
	if search && (q.LineStart > 0 || q.LineEnd > 0 || q.Before > 0 || q.After > 0 || q.Tail > 0) {
		return Reply{}, fmt.Errorf("line/context/tail selection belongs to conversation_read")
	}
	budget := DefaultBytes
	maximum := MaxInlineBytes
	if q.Output == "file" {
		budget = MaxFileBytes
		maximum = MaxFileBytes
	}
	if q.MaxBytes != 0 {
		budget = q.MaxBytes
	}
	if budget < 256 || budget > maximum {
		return Reply{}, fmt.Errorf("max_bytes must be 256..%d", maximum)
	}
	var re *regexp.Regexp
	if q.Match == "regex" {
		pattern := q.Query
		if q.IgnoreCase {
			pattern = "(?i)" + pattern
		}
		var err error
		re, err = regexp.Compile(pattern)
		if err != nil {
			return Reply{}, fmt.Errorf("invalid RE2 expression: %w", err)
		}
	}
	v, err := s.resolve(ctx, q.Session)
	if err != nil {
		return Reply{}, err
	}
	q.Session = v.ID
	events, skipped, err := s.readEvents(ctx, v)
	if err != nil && !errors.Is(err, errNoHistory) {
		return Reply{}, err
	}
	r := details(v, events, skipped, now)
	if err != nil {
		r.Message = noHistoryMessage
	}
	r.View = q.View
	r.Since = q.Since
	r.Until = q.Until
	if q.SnapshotSeq == nil {
		q.SnapshotSeq = &r.SnapshotSeq
	} else {
		if *q.SnapshotSeq > r.SnapshotSeq {
			return Reply{}, fmt.Errorf("snapshot is ahead of retained history")
		}
		r.SnapshotSeq = *q.SnapshotSeq
	}
	if last > r.SnapshotSeq {
		return Reply{}, fmt.Errorf("cursor is ahead of snapshot")
	}
	selected := map[uint64]bool{}
	exists := map[uint64][]Unavailable{}
	var candidates []Event
	for _, e := range events {
		if e.Seq > r.SnapshotSeq {
			break
		}
		exists[e.Seq] = unavailable(e)
		if out, ok := rendered(e, q); ok {
			candidates = append(candidates, out)
		}
	}
	for _, seq := range q.Seqs {
		if seq == 0 {
			return Reply{}, fmt.Errorf("seq must be positive")
		}
		idx := sort.Search(len(candidates), func(i int) bool { return candidates[i].Seq >= seq })
		found := idx < len(candidates) && candidates[idx].Seq == seq
		if _, ok := exists[seq]; !ok || seq <= r.TrimmedThrough {
			r.MissingSeqs = append(r.MissingSeqs, seq)
		} else if !found {
			r.UnavailableSeqs = append(r.UnavailableSeqs, seq)
			if q.View == "raw" {
				r.Unavailable = append(r.Unavailable, exists[seq]...)
			}
		}
		if found {
			for i := max(0, idx-q.Before); i < min(len(candidates), idx+q.After+1); i++ {
				selected[candidates[i].Seq] = true
			}
		}
	}
	lo, _ := time.Parse(time.RFC3339Nano, q.Since)
	hi, _ := time.Parse(time.RFC3339Nano, q.Until)
	query := q.Query
	if q.IgnoreCase {
		query = strings.ToLower(query)
	}
	matches := func(e Event) bool {
		if (len(q.Seqs) > 0 && !selected[e.Seq]) || (!lo.IsZero() && e.Time.Before(lo)) || (!hi.IsZero() && !e.Time.Before(hi)) {
			return false
		}
		if query == "" && re == nil {
			return true
		}
		target := e.Text
		if q.View == "raw" {
			target = string(e.Raw)
			if e.Raw == nil {
				target = string(e.RawBase64)
			}
		} else if e.Payload != nil {
			target += "\n" + string(e.Payload)
		}
		if re != nil {
			return re.MatchString(target)
		}
		if q.IgnoreCase {
			target = strings.ToLower(target)
		}
		return strings.Contains(target, query)
	}
	if q.Tail > 0 && !continued {
		remaining := q.Tail
		for i := len(candidates) - 1; i >= 0; i-- {
			if err := ctx.Err(); err != nil {
				return Reply{}, err
			}
			if matches(candidates[i]) {
				remaining--
				if remaining == 0 {
					// The cursor will keep this lower bound even if the
					// first selected event does not fit the page.
					last = candidates[i].Seq - 1
					break
				}
			}
		}
	}
	used := 0
	count := 0
	start := sort.Search(len(candidates), func(i int) bool { return candidates[i].Seq > last })
	for _, e := range candidates[start:] {
		if err := ctx.Err(); err != nil {
			return Reply{}, err
		}
		if !matches(e) {
			continue
		}
		if q.LineStart > 0 || q.LineEnd > 0 {
			lines := strings.Split(e.Text, "\n")
			start := max(1, q.LineStart)
			end := len(lines)
			if q.LineEnd > 0 {
				end = min(end, q.LineEnd)
			}
			if start > end {
				return Reply{}, fmt.Errorf("line range outside message")
			}
			e.Text = strings.Join(lines[start-1:end], "\n")
			e.LineStart = start
			e.LineEnd = end
		}
		body, _ := json.Marshal(e)
		cost := len(body)
		if q.Output == "file" {
			cost++
		}
		if count >= q.Limit || (!search && used+cost > budget) {
			r.HasMore = true
			r.NextCursor = cursor(q, op, last)
			if count == 0 {
				r.OversizedSeqs = []uint64{e.Seq}
				r.Message = "Event exceeds body budget; request output=file, a larger max_bytes, or a message line range."
			}
			break
		}
		count++
		last = e.Seq
		if search {
			r.Hits = append(r.Hits, Hit{e.Seq, e.Time, len(body)})
			r.ReturnedBytes += len(body)
		} else {
			r.Bodies = append(r.Bodies, e)
			r.ReturnedBytes += len(body)
			used += cost
		}
	}
	r.EventCount = count
	// Last, so it is not overwritten by the body-budget message: both can be
	// true of one reply and describe different limits.
	noteRecording(&r, q, events)
	noteUnreadable(&r, skipped)
	if !search && q.Output == "file" {
		if err = s.export(ctx, q, &r); err != nil {
			return Reply{}, err
		}
	}
	return r, nil
}

// noteUnreadable names records that exceeded the storage read limit. It is not
// OversizedSeqs: that one means an event did not fit this page's byte budget,
// and its remedies -- output=file, a larger max_bytes, a line range -- do
// nothing here. A caller told to retry with a file would fail the same way.
func noteUnreadable(r *Reply, skipped []unreadable) {
	if len(skipped) == 0 {
		return
	}
	largest := 0
	for _, v := range skipped {
		largest = max(largest, v.Bytes)
		r.UnreadableSeqs = append(r.UnreadableSeqs, v.Seq)
	}
	note := fmt.Sprintf("%d committed record(s) exceed the %d MiB record limit and were skipped; the largest is %d MiB. The remaining history was scanned.",
		len(skipped), MaxRecordBytes>>20, largest>>20)
	if len(skipped) == 1 {
		where := fmt.Sprintf("seq %d", skipped[0].Seq)
		note = fmt.Sprintf("%s is %d MiB, over the %d MiB record limit, and was skipped. The remaining history was scanned.",
			where, skipped[0].Bytes>>20, MaxRecordBytes>>20)
	}
	if r.Message == "" {
		r.Message = note
		return
	}
	r.Message += " " + note
}
