package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/lesomnus/cxz/api"
)

// Searching is a find bar over the open conversation: the question is "where did
// I say that", and the answer is a place to go. The bar counts the matches and
// the transcript moves, which is what every editor's find does and what the
// hands already expect.
const (
	searchDebounce = 300 * time.Millisecond
	// Matches are walked with Enter, not read, so there can be many.
	sessionMatchLimit = 500
	searchSnippet     = 160
)

// searchMatch is one hit: where it is.
type searchMatch struct {
	session string
	seq     uint64
}

type searchOverlay struct {
	query   string
	typed   string // What the last query was run for, to notice a stale reply.
	cursor  int    // Byte offset of the caret in query.
	matches []searchMatch
	index   int // The match the transcript is on.
	// generation rises with every query, so a reply that arrives after the one
	// that replaced it is dropped rather than shown.
	generation uint64
	running    bool
	message    string
	pending    int32
	cancel     context.CancelFunc
}

type searchResult struct {
	generation uint64
	query      string
	matches    []searchMatch
	pending    int32
	err        error
}

type searchDebounced struct {
	generation uint64
	query      string
}

// searchAvailable keeps the find bar out of the screens that are not a
// conversation, and out of anything already holding the keyboard for its own
// text: a shortcut that steals a character from a dialog is worse than one that
// is unavailable for a moment.
func (m *model) searchAvailable() bool {
	return m.search == nil && m.report == nil && m.redactDialog == nil &&
		m.pasteDialog == nil && m.restartConfirm == nil && m.modelPicker == nil &&
		!m.errorFocused() && !m.terminalFocused() &&
		!m.questionFocused() && !m.selectingTools()
}

// openSearch opens the find bar.
func (m *model) openSearch() tea.Cmd {
	m.search = &searchOverlay{}
	return nil
}

func (m *model) closeSearch() {
	if m.search == nil {
		return
	}
	if m.search.cancel != nil {
		m.search.cancel()
	}
	m.search = nil
}

// searchKey drives the bar. Everything that is not navigation is text, because
// a find bar that swallows characters to use as shortcuts is a find bar that
// cannot search for them.
func (m *model) searchKey(k tea.KeyMsg) tea.Cmd {
	p := m.search
	if p == nil {
		return nil
	}
	if k.Paste {
		return m.searchInsert(p, string(k.Runes))
	}
	switch k.String() {
	case "esc", "ctrl+q":
		m.closeSearch()
		return nil
	case "ctrl+d":
		return tea.Quit
	case "ctrl+f":
		return m.runSearch(p)
	case "enter":
		return m.step(p, 1)
	case "shift+tab":
		return m.step(p, -1)
	case "tab":
		return nil
	case "up":
		return m.step(p, -1)
	case "down":
		return m.step(p, 1)
	case "pgup":
		return m.step(p, -5)
	case "pgdown":
		return m.step(p, 5)
	case "backspace":
		if p.cursor > 0 {
			_, size := lastRune(p.query[:p.cursor])
			p.query = p.query[:p.cursor-size] + p.query[p.cursor:]
			p.cursor -= size
			return m.afterTyping(p)
		}
		return nil
	case "delete":
		if p.cursor < len(p.query) {
			_, size := firstRune(p.query[p.cursor:])
			p.query = p.query[:p.cursor] + p.query[p.cursor+size:]
			return m.afterTyping(p)
		}
		return nil
	case "left":
		if p.cursor > 0 {
			_, size := lastRune(p.query[:p.cursor])
			p.cursor -= size
		}
		return nil
	case "right":
		if p.cursor < len(p.query) {
			_, size := firstRune(p.query[p.cursor:])
			p.cursor += size
		}
		return nil
	case "home", "ctrl+a":
		p.cursor = 0
		return nil
	case "end", "ctrl+e":
		p.cursor = len(p.query)
		return nil
	case "ctrl+u":
		p.query, p.cursor = "", 0
		return m.afterTyping(p)
	}
	if len(k.Runes) > 0 {
		return m.searchInsert(p, string(k.Runes))
	}
	return nil
}

func (m *model) searchInsert(p *searchOverlay, text string) tea.Cmd {
	text = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		return r
	}, text)
	if len(p.query)+len(text) > 4096 {
		return nil
	}
	p.query = p.query[:p.cursor] + text + p.query[p.cursor:]
	p.cursor += len(text)
	return m.afterTyping(p)
}

// afterTyping searches as the query is typed: the corpus is one conversation, and
// the cost of being wrong is a scroll.
func (m *model) afterTyping(p *searchOverlay) tea.Cmd {
	p.message = ""
	p.generation++
	generation, query := p.generation, p.query
	return tea.Tick(searchDebounce, func(time.Time) tea.Msg {
		return searchDebounced{generation: generation, query: query}
	})
}

func (m *model) runSearch(p *searchOverlay) tea.Cmd {
	if strings.TrimSpace(p.query) == "" {
		p.matches, p.index, p.message = nil, 0, ""
		return nil
	}
	session := m.current()
	if session == nil {
		p.message = "No conversation is open."
		return nil
	}
	if p.cancel != nil {
		p.cancel()
	}
	p.generation++
	p.running, p.typed = true, p.query
	request := &api.SearchRequest{
		Query: p.query, IgnoreCase: true, IncludeTools: true,
		Snippet: searchSnippet, Limit: sessionMatchLimit,
		Sessions: []string{session.Id},
	}
	generation, query := p.generation, p.query
	ctx, cancel := context.WithCancel(m.ctx)
	p.cancel = cancel
	client := m.client
	return func() tea.Msg {
		defer cancel()
		call, stop := context.WithTimeout(ctx, 30*time.Second)
		defer stop()
		out := searchResult{generation: generation, query: query}
		stream, err := client.Search(call, request)
		if err != nil {
			out.err = err
			return out
		}
		for {
			reply, err := stream.Recv()
			if err != nil {
				if call.Err() != nil && ctx.Err() == nil {
					out.err = fmt.Errorf("search timed out")
				} else if ctx.Err() == nil && !isStreamEnd(err) {
					out.err = err
				}
				return out
			}
			if v := reply.Summary; v != nil {
				out.pending = v.Pending
				return out
			}
			v := reply.Visit
			if v == nil {
				continue
			}
			for _, h := range v.Hits {
				out.matches = append(out.matches, searchMatch{session: v.SessionId, seq: h.Seq})
			}
		}
	}
}

func (m *model) receiveSearch(v searchResult) tea.Cmd {
	p := m.search
	if p == nil || v.generation != p.generation {
		return nil
	}
	p.running = false
	p.matches, p.index, p.pending = v.matches, 0, v.pending
	if v.err != nil {
		p.message = v.err.Error()
		return nil
	}
	p.message = ""
	if len(v.matches) == 0 {
		p.message = "No match in this session."
		return nil
	}
	// The newest match, which is where a person looking for what they just said
	// expects to land.
	return m.reveal(p.matches[0])
}

func (m *model) receiveSearchDebounce(v searchDebounced) tea.Cmd {
	p := m.search
	if p == nil || v.generation != p.generation || v.query != p.query {
		return nil
	}
	return m.runSearch(p)
}

// step moves the transcript to the next match within one conversation, wrapping
// because a find bar that stops at the end makes a person retype the query.
func (m *model) step(p *searchOverlay, by int) tea.Cmd {
	if len(p.matches) == 0 {
		if p.typed != p.query {
			return m.runSearch(p)
		}
		return nil
	}
	p.index = ((p.index+by)%len(p.matches) + len(p.matches)) % len(p.matches)
	return m.reveal(p.matches[p.index])
}

// reveal moves the transcript onto a match, loading older history until the
// match is in it. Both halves already exist: a row knows which event it belongs
// to, and a position that is not loaded yet is reached by the same mechanism
// that restores a reading position across a restart.
func (m *model) reveal(hit searchMatch) tea.Cmd {
	s := m.current()
	if s == nil || s.Id != hit.session {
		return nil
	}
	position := float64(hit.seq)
	if len(m.historyPositions) > 0 && m.historyPositions[0] <= position {
		for row, at := range m.historyPositions {
			if at >= position {
				// A third of a screen above the match, so the lines that led to
				// it are visible. Leaving the bottom is what stops following;
				// there is no flag for it, and the window's own detached state
				// means something else.
				m.view.SetYOffset(max(0, row-m.view.Height/3))
				return nil
			}
		}
	}
	m.autoRestorePosition = position
	return m.loadOlderHistory()
}

// searchBar is the overlay: a line of query and a line of state.
func (m *model) searchBar(view string) string {
	p := m.search
	if p == nil || m.width < 20 {
		return view
	}
	width := max(8, m.width-4)
	content := []string{focus.Bold(true).Render("Search session") + "  " + m.searchField(width-20)}
	content = append(content, muted.Render(clip(m.searchStatus(), width)))
	return overlayTop(view, content, m.width, true)
}

func (m *model) searchField(width int) string {
	p := m.search
	text := p.query
	if text == "" {
		return muted.Render("type to search")
	}
	// The caret is drawn rather than placed, because the cursor belongs to the
	// composer and taking it would make the transcript look dead.
	at := min(p.cursor, len(text))
	out := text[:at] + focus.Render("▎") + text[at:]
	return clip(safeText(out), max(8, width))
}

func (m *model) searchStatus() string {
	p := m.search
	if p.message != "" {
		return p.message
	}
	if p.running {
		return "searching…"
	}
	parts := []string{}
	if len(p.matches) > 0 {
		parts = append(parts, fmt.Sprintf("%d/%d", p.index+1, len(p.matches)))
	}
	if p.pending > 0 {
		parts = append(parts, fmt.Sprintf("%d not yet indexed", p.pending))
	}
	parts = append(parts, "Enter next · Shift+Tab previous · Esc close")
	return strings.Join(parts, " · ")
}

func firstRune(s string) (rune, int) {
	for i, r := range s {
		_ = i
		return r, len(string(r))
	}
	return 0, 0
}

func lastRune(s string) (rune, int) {
	last := rune(0)
	size := 0
	for _, r := range s {
		last, size = r, len(string(r))
	}
	return last, size
}

func isStreamEnd(err error) bool {
	return err != nil && (err == context.Canceled || strings.Contains(err.Error(), "EOF"))
}
