package tui

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/internal/transcripthistory"
	"google.golang.org/grpc"
)

// A bounded journal, with the newer turns heavy enough that one page of them
// fills the scroll window on its own -- a session that started running long
// commands, which is when the window has to choose what to give up.
type journalClient struct {
	api.SessionsClient
	total, heavy uint64
}

// Transcript pages the fake journal the way a runtime does: through the real
// projection, fenced by a snapshot. Paging rows rather than records is what the
// window under test now holds, so a fake that answered records would be testing
// a shape nothing sends.
func (c *journalClient) Transcript(_ context.Context, r *api.TranscriptRequest, _ ...grpc.CallOption) (*api.TranscriptReply, error) {
	all := trimFixture(0, int(c.total))
	for _, e := range all {
		if e.Seq > c.heavy && e.Kind == "assistant" {
			e.Text = strings.Repeat(e.Text, 12)
		}
	}
	return transcripthistory.FromEvents(all, r)
}

func (c *journalClient) History(_ context.Context, r *api.WatchRequest, _ ...grpc.CallOption) (*api.EventBatch, error) {
	b := &api.EventBatch{}
	if r.AfterSeq >= c.total {
		return b, nil
	}
	b.Events = trimFixture(r.AfterSeq, int(min(128, c.total-r.AfterSeq)))
	for _, e := range b.Events {
		if e.Seq > c.heavy && e.Kind == "assistant" {
			e.Text = strings.Repeat(e.Text, 12)
		}
	}
	return b, nil
}

// Reading back through a long journal detaches the window from the live tail.
// Scrolling down again then fetches newer pages, and the window has to evict to
// hold them -- but the reader is standing at the old end, which is exactly what
// evicting the old end takes away. Losing it drops them at the top of whatever
// survived, several screens from where they were and past events they never
// saw, so scrolling down reads as jumping backwards into old conversation.
func TestScrollingDownKeepsTheReaderInPlace(t *testing.T) {
	m := conversationModel()
	m.windowPolicy = &historypolicy.Window{MiB: 1}
	m.client = &journalClient{total: 20000, heavy: 16600}
	m.applyHistoryPage(historyPage{id: "s", start: 19872, initial: true, rows: rowsOf(trimFixture(19872, 128))})
	// Only page back until the byte limit detaches the window. Additional
	// heavy pages repeat expensive Markdown rendering without changing the
	// boundary condition exercised by the forward scroll below.
	for pages := 0; pages < 14 && !m.historyWindow("s").detached; pages++ {
		m.historyWindow("s").direction = -1
		m.view.GotoTop()
		cmd := m.loadOlderHistory()
		if cmd == nil {
			break
		}
		m.Update(cmd())
	}
	if !m.historyWindow("s").detached {
		t.Fatal("reading back never detached the window from the tail")
	}
	m.view.GotoBottom()
	before := ansi.Strip(m.view.View())
	anchor, loaded := m.historyAnchor(), m.rows["s"]
	first, tail := loaded[0].Seq, loaded[len(loaded)-1].Seq
	_, cmd := m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress, X: m.contentOffset() + 5, Y: 3})
	if cmd == nil {
		t.Fatal("scrolling down at the loaded tail did not fetch newer history")
	}
	m.Update(cmd())
	loaded = m.rows["s"]
	if loaded[0].Seq <= first {
		t.Fatal("newer history did not evict older events; byte-limit boundary was not exercised")
	}
	if loaded[len(loaded)-1].Seq <= tail {
		t.Fatal("no newer events were taken")
	}
	if ansi.Strip(m.view.View()) != before {
		t.Fatal("loading newer history moved the reader off what they were reading")
	}
	// Contiguous with what they had: the window may not open past the end of
	// the old one, or the events between are skipped without being shown.
	if loaded[0].Seq > tail {
		t.Fatalf("window skipped events %d..%d", tail, loaded[0].Seq)
	}
	if float64(loaded[0].Seq) > anchor {
		t.Fatalf("evicted the turn the reader was in: window starts at %d, reader at %.1f", loaded[0].Seq, anchor)
	}
}

// lateClient answers with a page just as the time to fetch it ends.
type lateClient struct{ journalClient }

func (c *lateClient) Transcript(ctx context.Context, r *api.TranscriptRequest, _ ...grpc.CallOption) (*api.TranscriptReply, error) {
	<-ctx.Done()
	return c.journalClient.Transcript(ctx, r)
}

// The time a page may take is the network's. It covered drawing the page too,
// so a host too busy to draw one in what was left threw it away, and then the
// same one again.
func TestAPageThatCameIsDrawnHoweverLong(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := conversationModel()
		m.ctx = t.Context()
		m.client = &lateClient{journalClient{total: 1000, heavy: 1000}}
		m.applyHistoryPage(historyPage{id: "s", start: 872, initial: true, rows: rowsOf(trimFixture(872, 128))})
		m.view.GotoTop()
		older := m.requestOlderHistory(false)
		if older == nil {
			t.Fatal("no older page was asked for")
		}
		start := time.Now()
		if page := older().(historyPage); page.err != nil || len(page.rows) == 0 || len(page.prepared) == 0 {
			t.Error("an older page that came was dropped:", page.err)
		}
		if d := time.Since(start); d != 10*time.Second {
			t.Error("the fetch was not bounded:", d)
		}
		m.historyWindow("s").detached = true
		newer := m.requestNewerHistory(true)
		if newer == nil {
			t.Fatal("no newer page was asked for")
		}
		if page := newer().(historyWindowPage).page; page.err != nil || len(page.rows) == 0 || len(page.prepared) == 0 {
			t.Error("a newer page that came was dropped:", page.err)
		}
	})
}
