package tui

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/internal/settings"
	"google.golang.org/protobuf/proto"
)

// historyTurnClosed says a turn has ended, in what a row can show. A turn that
// completed leaves no turn_end row at all -- the projection folds that record
// away once its metrics are on the response -- so the response carrying them is
// the signal. A turn that ended any other way keeps its turn_end row, because
// there was no completion to fold.
//
// Between them every finished turn is visible, which is what the bound needs:
// a window with no boundaries in sight would never evict anything.
func historyTurnClosed(e *api.Event) bool {
	return e.Kind == "turn_end" || e.Kind == "assistant" && len(e.GetResponse().GetCompletionJson()) > 0
}

type historyWindow struct {
	floor         uint64
	tail          uint64
	detached      bool
	loading       bool
	generation    uint64
	direction     int
	measured      int
	boundaryReady bool
	measuredBytes int
	measuredTurns int
	first         *api.Event
	last          *api.Event
}

func (m *model) historyWindow(id string) *historyWindow {
	if m.historyWindows == nil {
		m.historyWindows = map[string]*historyWindow{}
	}
	if m.historyWindows[id] == nil {
		m.historyWindows[id] = &historyWindow{}
	}
	return m.historyWindows[id]
}
func historyBatchFloor(events []*api.Event) uint64 {
	var n uint64
	for _, e := range events {
		n = max(n, core.HistoryFloor(e.Kind, e.Payload))
	}
	return n
}
func pruneCache[K comparable, V any](cache map[K]V, loaded func(K) bool) {
	for key := range cache {
		if !loaded(key) {
			delete(cache, key)
		}
	}
}

// Trimming removes events from one end of the window; the rows of every event
// that survives are still valid. Discarding them all would re-render the whole
// window on the UI goroutine, including the page that was just prepared off it,
// so keep what is still loaded and drop only the rest.
func (m *model) dropUnloadedRenderCaches() {
	loaded := make(map[*api.Event]bool, m.loadedEvents())
	for _, events := range m.rows {
		for _, e := range events {
			loaded[e] = true
		}
	}
	// Two stores, two sets: a drawing is keyed by the row it drew, and a parsed
	// record by the record it parsed. Keeping a drawing alive because the
	// record behind it is still held would keep the window's worth of rendered
	// text after the rows left.
	records := map[*api.Event]bool{}
	for _, events := range m.events {
		for _, e := range events {
			records[e] = true
		}
	}
	keep := func(e *api.Event) bool { return e == nil || loaded[e] }
	pruneCache(m.renderedResponses, keep)
	pruneCache(m.renderedInputs, func(k inputRenderKey) bool { return keep(k.event) })
	pruneCache(m.renderedSummaries, func(k summaryRenderKey) bool { return keep(k.event) })
	pruneCache(m.renderedTools, func(k toolRenderKey) bool { return keep(k.event) })
	pruneCache(m.quotaParses, func(k quotaParseKey) bool { return k.event == nil || records[k.event] })
	pruneCache(m.hiddenEvents, keep)
	// A single entry whose key carries the window edges: it revalidates itself.
	m.contextStatusCache = nil
}

// loadedEvents counts the display list, which is what the window bounds and
// what the render caches are keyed by.
func (m *model) loadedEvents() int {
	n := 0
	for _, events := range m.rows {
		n += len(events)
	}
	return n
}
func (m *model) applyHistoryFloor(id string, floor uint64) {
	w := m.historyWindow(id)
	if floor <= w.floor {
		return
	}
	w.floor = floor
	w.measured = 0
	w.first = nil
	w.last = nil
	var keep []*api.Event
	for _, e := range m.rows[id] {
		if e.Seq > floor {
			keep = append(keep, e)
		}
	}
	if m.rows == nil {
		m.rows = map[string][]*api.Event{}
	}
	m.rows[id] = keep
	if m.historyStart == nil {
		m.historyStart = map[string]uint64{}
	}
	m.historyStart[id] = max(m.historyStart[id], floor)
	m.dropUnloadedRenderCaches()
}

// Bound by whole input turns. One oversized turn remains intact. Browsing older
// pages evicts the newer end; live following evicts the older end. keep is the
// journal coordinate the reader is looking at, or zero when nobody is: the turn
// holding it is never evicted, so a page fetched on their behalf cannot take
// the ground they are standing on.
//
// A turn begins at an input row that follows a turn which ended, and both parts
// matter. Taking every input as a boundary was tried: it splits a turn the
// reader steered -- typing while the agent works is an input mid-turn -- and
// evicting at that point takes away the half they were reading.
func (m *model) limitHistory(id string, older bool, keep float64) bool {
	events := m.rows[id]
	p := m.windowPreference()
	maxBytes, maxTurns := p.Limits()
	w := m.historyWindow(id)
	if len(events) == 0 {
		w.measured = 0
		w.first = nil
		w.last = nil
		return false
	}
	if w.measured+1 == len(events) && w.measured > 0 && w.first == events[0] && w.last == events[len(events)-2] {
		e := events[len(events)-1]
		w.measuredBytes += proto.Size(e)
		if e.Kind == "input" {
			if w.boundaryReady {
				w.measuredTurns++
			}
			w.boundaryReady = false
		}
		if historyTurnClosed(e) {
			w.boundaryReady = true
		}
	} else {
		w.measuredBytes, w.measuredTurns = 0, 1
		w.boundaryReady = false
		for i, e := range events {
			w.measuredBytes += proto.Size(e)
			if e.Kind == "input" {
				if i > 0 && w.boundaryReady {
					w.measuredTurns++
				}
				w.boundaryReady = false
			}
			if historyTurnClosed(e) {
				w.boundaryReady = true
			}
		}
	}
	w.measured = len(events)
	w.first = events[0]
	w.last = events[len(events)-1]
	if w.measuredTurns <= 1 || w.measuredBytes <= maxBytes && w.measuredTurns <= maxTurns {
		return false
	}
	starts := []int{0}
	bytes := make([]int, len(events)+1)
	ready := false
	for i, e := range events {
		bytes[i+1] = bytes[i] + proto.Size(e)
		if e.Kind == "input" {
			if i > 0 && ready {
				starts = append(starts, i)
			}
			ready = false
		}
		if historyTurnClosed(e) {
			ready = true
		}
	}
	if len(events) == 0 {
		return false
	}
	starts = append(starts, len(events))
	// The turn the reader is in: eviction stops at it from either side. Reaching
	// the budget then costs the surplus page instead of their place in the
	// conversation, and the events between are not silently skipped.
	held := -1
	if keep > 0 {
		for i := len(starts) - 2; i >= 0; i-- {
			if float64(events[starts[i]].Seq) <= keep {
				held = i
				break
			}
		}
	}
	lo, hi := 0, len(starts)-1
shrink:
	for hi-lo > 1 && (hi-lo > maxTurns || bytes[starts[hi]]-bytes[starts[lo]] > maxBytes) {
		dropOlder := lo+1 <= hi-1 && (held < 0 || lo+1 <= held)
		dropNewer := hi-1 >= lo+1 && (held < 0 || hi-1 >= held+1)
		switch {
		case dropNewer && (older || !dropOlder):
			hi--
		case dropOlder:
			lo++
		default:
			// Only the reader's own turn is left to give up. Keep it, as an
			// oversized single turn is already kept whole.
			break shrink
		}
	}
	from, to := starts[lo], starts[hi]
	if from == 0 && to == len(events) {
		return false
	}
	w.measured = 0
	w.first = nil
	w.last = nil
	if to < len(events) {
		w.detached = true
		w.tail = events[to-1].Seq
	}
	m.rows[id] = append([]*api.Event(nil), events[from:to]...)
	if m.historyStart == nil {
		m.historyStart = map[string]uint64{}
	}
	if from > 0 {
		m.historyStart[id] = max(w.floor, m.rows[id][0].Seq-1)
	}
	started := time.Now()
	m.dropUnloadedRenderCaches()
	// A trim is what makes the loaded row count fall while paging; record it so
	// a slow rebuild next to it has a visible cause.
	m.debugRecorder.Add(debugEvent{
		Kind: "history_trim", Type: map[bool]string{true: "newer", false: "older"}[older],
		Duration: time.Since(started).Microseconds(), Count: len(events) - (to - from),
		Events: to - from, Turns: hi - lo, Bytes: bytes[to] - bytes[from],
	})
	return true
}

// Where the reader is, when they are reading this session. Eviction driven by
// their own scrolling must not move them; eviction driven by live output still
// has to keep the newest events, so that path passes nothing.
func (m *model) readerAnchor(id string) float64 {
	if s := m.current(); s == nil || s.Id != id {
		return 0
	}
	return m.historyAnchor()
}
func (m *model) historyAnchor() float64 {
	if len(m.historyPositions) == 0 {
		return 0
	}
	return m.historyPositions[min(m.view.YOffset, len(m.historyPositions)-1)]
}
func (m *model) restoreHistoryAnchor(anchor float64) {
	if anchor == 0 {
		return
	}
	for i, p := range m.historyPositions {
		if p >= anchor {
			m.view.SetYOffset(i)
			return
		}
	}
}

type historyWindowPage struct {
	page       historyPage
	generation uint64
	after      uint64
	latest     bool
}

func (m *model) requestNewerHistory(latest bool) tea.Cmd {
	s := m.current()
	if s == nil {
		return nil
	}
	w := m.historyWindow(s.Id)
	if !w.detached || (!latest && (w.loading || w.direction <= 0)) {
		return nil
	}
	if !latest && m.view.TotalLineCount()-m.view.YOffset > m.view.Height*7 {
		return nil
	}
	events := m.rows[s.Id]
	after := w.tail
	if after == 0 && len(events) > 0 {
		after = events[len(events)-1].Seq
	}
	if latest {
		// The tail, counted in rows: ask for the newest page and let the
		// snapshot fence it, rather than guessing a journal coordinate a
		// readable page might start at.
		after = 0
		w.generation++
		w.direction = 1
		delete(m.historyLoading, s.Id)
	}
	w.loading = true
	id, agent, width, generation := s.Id, s.Agent, m.view.Width, w.generation
	return func() tea.Msg {
		r := &api.TranscriptRequest{AfterSeq: after}
		if latest {
			r = &api.TranscriptRequest{}
		}
		// Only the fetch has a deadline, its own. Drawing what came is not the
		// network's to time out: on a slow host that dropped a page already
		// here, and the next attempt at it as well.
		reply, err := m.fetchTranscript(m.ctx, id, r, "newer")
		page := historyPage{id: id, start: after, err: err}
		if reply != nil {
			page.rows, page.events = reply.Events, reply.Metadata
			page.snapshotSeq, page.hasOlder = reply.SnapshotSeq, reply.HasOlder
			if latest && len(reply.Events) > 0 && reply.HasOlder {
				page.start = reply.Events[0].Seq - 1
			}
		}
		return historyWindowPage{m.prepareHistoryPage(m.ctx, page, agent, width), generation, after, latest}
	}
}
func (m *model) applyWindowPage(result historyWindowPage) tea.Cmd {
	p := result.page
	w := m.historyWindow(p.id)
	if w.generation != result.generation {
		return nil
	}
	w.loading = false
	if !result.latest && w.tail != 0 && w.tail != result.after {
		return nil
	}
	if p.err != nil {
		m.showError("History: " + p.err.Error())
		return nil
	}
	anchor := m.historyAnchor()
	m.applyHistoryFloor(p.id, historyBatchFloor(p.rows))
	if result.latest {
		m.rows[p.id] = nil
		m.historyStart[p.id] = max(p.start, w.floor)
	}
	events := m.rows[p.id]
	last := result.after
	if len(events) > 0 {
		last = events[len(events)-1].Seq
	}
	for _, e := range p.rows {
		if e.Seq > last && e.Seq > w.floor {
			last = e.Seq
			m.rows[p.id] = append(m.rows[p.id], e)
		}
	}
	if p.snapshotSeq > last {
		last = p.snapshotSeq
	}
	w.tail = last
	w.detached = last < m.cursor[p.id]
	m.mergePreparedHistory(p)
	m.mergeRecords(p.id, p.events)
	// Latest takes the reader to the tail on purpose, and has already dropped
	// the rows their old coordinate pointed at.
	keep := 0.0
	if !result.latest {
		keep = m.readerAnchor(p.id)
	}
	m.limitHistory(p.id, false, keep)
	if s := m.current(); s != nil && s.Id == p.id {
		m.render()
		if result.latest {
			m.view.GotoBottom()
		} else {
			m.restoreHistoryAnchor(anchor)
		}
	}
	return nil
}

// limitRecords bounds the record store, which is not the display list and is
// not bounded like one: nothing scrolls through records, and what reads them
// wants the latest of a kind. So this keeps a flat tail rather than whole
// turns, and never evicts on a reader's behalf.
func (m *model) limitRecords(id string) bool {
	const keep = 4096
	events := m.events[id]
	if len(events) <= keep {
		return false
	}
	m.events[id] = append([]*api.Event(nil), events[len(events)-keep:]...)
	m.dropUnloadedRenderCaches()
	return true
}

func (m *model) windowPreference() historypolicy.Window {
	if m.windowPolicy != nil {
		return *m.windowPolicy
	}
	if m.ctx == nil {
		return historypolicy.Window{}
	}
	return settings.From(m.ctx).History
}
