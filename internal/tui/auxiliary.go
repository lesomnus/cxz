package tui

import (
	"context"
	"fmt"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/auxiliary"
	"slices"
	"strings"
	"time"
)

type auxiliaryResult struct {
	version                     uint64
	connection, session, action string
	reply                       auxiliary.Reply
	err                         error
}

func (m *model) auxiliaryRequest(r auxiliary.Request) tea.Cmd {
	connection := m.connectionRef()
	action := r.Action
	if action == "apply" {
		r.Action = "status"
	}
	version := m.auxiliaryVersions[connection+"/"+r.Session]
	ctx, client := m.contextFor(connection), m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		v := auxiliaryResult{version: version, connection: connection, session: r.Session, action: action}
		v.reply, v.err = auxCall(ctx, client, r)
		return v
	}
}

// auxCall is the one place the view's request becomes aux calls. The view keeps
// asking in its own terms -- a row, a task, a session -- and each of those is
// now a method rather than an action string inside a payload.
func auxCall(ctx context.Context, client api.SessionsClient, r auxiliary.Request) (auxiliary.Reply, error) {
	switch r.Action {
	case "status":
		out, err := client.AuxStatus(ctx, &api.AuxStatusInput{SessionId: r.Session})
		return auxStateOf(out), err
	case "title":
		out, err := client.AuxRun(ctx, &api.AuxRunInput{SessionId: r.Session, Kinds: []string{"title"}, Text: r.Text})
		return auxStateOf(out), err
	case "session":
		if r.Enabled != nil {
			out, err := client.AuxPrefer(ctx, &api.AuxPreferInput{
				SessionId:   r.Session,
				Preferences: []*api.AuxPreference{{Kind: r.Task, Enabled: *r.Enabled}},
			})
			return auxStateOf(out), err
		}
		out, err := client.AuxRun(ctx, &api.AuxRunInput{SessionId: r.Session, Kinds: []string{r.Task}})
		return auxStateOf(out), err
	}
	return auxiliary.Reply{}, fmt.Errorf("unknown auxiliary request %q", r.Action)
}

func auxStateOf(out *api.AuxState) auxiliary.Reply {
	if out == nil {
		return auxiliary.Reply{}
	}
	reply := auxiliary.Reply{Message: out.Message, Job: auxJobOf(out.Current)}
	if out.Title != "" {
		reply.Title = &auxiliary.TitleState{Text: out.Title}
	}
	for _, s := range out.Summaries {
		reply.Summaries = append(reply.Summaries, auxiliary.Summary{Run: s.RunId, Turn: s.Turn, Response: s.ResponseSeq, Text: s.Text})
	}
	// Only an answer that reported preferences replaces the ones held: a reply
	// that said nothing about them is not a reply that said they are off.
	if len(out.Preferences) > 0 {
		cfg := auxiliary.SessionConfig{}
		for _, p := range out.Preferences {
			switch p.Kind {
			case "summary":
				cfg.Summary, cfg.Since = p.Enabled, p.SinceMs
			case "suggestion":
				cfg.Suggestion, cfg.Since = p.Enabled, p.SinceMs
			}
		}
		reply.SessionConfig = &cfg
	}
	return reply
}

// auxJobOf reads the kinds a task was asked for and the results it has so far,
// which is how a run that already produced its summary shows it while the
// suggestion beside it is still being generated.
func auxJobOf(a *api.Aux) *auxiliary.Job {
	if a == nil {
		return nil
	}
	job := &auxiliary.Job{
		ID: a.Id, Session: a.SessionId, Run: a.RunId, Turn: a.Turn,
		Response: a.ResponseSeq,
		Revision: a.Revision, Status: a.State, Error: a.Message,
	}
	for _, kind := range a.Kinds {
		switch kind {
		case "summary":
			job.SummaryRequested = true
		case "suggestion":
			job.SuggestionRequested = true
		}
	}
	for _, r := range a.Results {
		switch r.Kind {
		case "summary":
			job.Summary = r.Text
		case "suggestion":
			job.Suggestion = r.Text
		}
	}
	for _, u := range a.Usage {
		job.Usage = append(job.Usage, auxiliary.Usage{Account: u.Account, Model: u.Model, Task: u.Kind, Data: u.Data})
	}
	return job
}
func (m *model) receiveAuxiliary(v auxiliaryResult) tea.Cmd {
	key := v.connection + "/" + v.session
	if v.version != m.auxiliaryVersions[key] {
		return nil
	}
	if v.action == "session" {
		delete(m.auxiliaryPending, key)
	}
	if v.connection != m.connectionRef() {
		return nil
	}
	if m.auxiliaryJobs == nil {
		m.auxiliaryJobs = map[string]*auxiliary.Job{}
	}
	if v.err != nil {
		m.auxiliaryError = v.err.Error()
		if v.action == "session" || v.action == "title" {
			if j := m.auxiliaryJobs[key]; j != nil && j.ID == "pending" {
				j.Status = "failed"
				j.Error = v.err.Error()
			}
			m.notice = safeText(v.err.Error())
			m.render()
		}
		return nil
	}
	m.auxiliaryError = ""
	if v.action == "title" {
		m.notice = v.reply.Message
		return m.refresh()
	}
	old := m.auxiliaryJobs[key]
	changedSummaries := !slices.Equal(m.auxiliarySummaries[key], v.reply.Summaries)
	if m.auxiliarySummaries == nil {
		m.auxiliarySummaries = map[string][]auxiliary.Summary{}
	}
	m.auxiliarySummaries[key] = v.reply.Summaries
	if v.action == "session" && v.reply.Message != "" {
		m.notice = safeText(v.reply.Message)
	}
	if v.reply.SessionConfig != nil {
		if m.auxiliaryConfigs == nil {
			m.auxiliaryConfigs = map[string]auxiliary.SessionConfig{}
		}
		m.auxiliaryConfigs[key] = *v.reply.SessionConfig
	}
	m.auxiliaryJobs[v.connection+"/"+v.session] = v.reply.Job
	if v.action == "apply" {
		if current := m.current(); current != nil && current.Id == v.session && m.input.Value() == "" {
			if text := m.suggestion(); text != "" {
				m.input.SetValue(text)
				m.input.CursorEnd()
				m.notice = "AI suggestion copied; review before sending"
			} else {
				m.notice = "No current AI suggestion"
			}
		}
	}
	if current := m.current(); current != nil && current.Id == v.session && (changedSummaries || !sameAuxiliaryJob(old, v.reply.Job)) {
		m.render()
	}

	return nil
}
func (m *model) auxiliaryJob() *auxiliary.Job {
	s := m.current()
	if s == nil {
		return nil
	}
	return m.auxiliaryJobs[m.connectionRef()+"/"+s.Id]
}
func (m *model) suggestion() string {
	s := m.current()
	j := m.auxiliaryJob()
	if s == nil || j == nil || (j.Status != "completed" && !(auxiliaryLoading(j) && !j.SuggestionRequested)) || j.Run != s.RunId || s.State != "idle" || len(m.pendingInputs[s.Id]) > 0 {
		return ""
	}
	for _, e := range m.events[s.Id] {
		if e.Kind == "input" && e.Seq > j.Turn {
			return ""
		}
	}
	return j.Suggestion
}
func (m *model) applySuggestion() tea.Cmd {
	if m.input.Value() != "" {
		m.notice = "Clear the draft before applying an AI suggestion"
		return nil
	}
	s := m.current()
	if s == nil {
		return nil
	}
	return m.auxiliaryRequest(auxiliary.Request{Action: "apply", Session: s.Id})
}
func sameAuxiliaryJob(a, b *auxiliary.Job) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.ID == b.ID && a.Status == b.Status && a.Summary == b.Summary && a.Suggestion == b.Suggestion && a.Error == b.Error && a.SummaryRequested == b.SummaryRequested && a.SuggestionRequested == b.SuggestionRequested
}
func auxiliaryDots(step int) string {
	n := step / 4 % 4
	return strings.Repeat(".", n) + strings.Repeat(" ", 3-n)
}
func auxiliaryLoading(j *auxiliary.Job) bool {
	return j != nil && (j.Status == "queued" || j.Status == "running")
}

// inlineSummary belongs to the response a turn ended on, not to the turn_end
// record: a reading projection folds that record away once it has put the
// turn's metrics on the response, so the response is the row a client can
// point at. auxiliary.Turn.Response is recorded for exactly this.
func (m *model) inlineSummary(e *api.Event) (string, bool) {
	j := m.auxiliaryJob()
	text := ""
	if s := m.current(); s != nil {
		for _, summary := range m.auxiliarySummaries[m.connectionRef()+"/"+s.Id] {
			if summary.Run == e.RunId && auxiliaryTurnRow(summary.Response, summary.Turn) == e.Seq {
				text = summary.Text
				break
			}
		}
	}
	if j == nil || j.Run != e.RunId || auxiliaryTurnRow(j.Response, j.Turn) != e.Seq {
		j = &auxiliary.Job{}
	}
	if j.Summary != "" {
		text = j.Summary
	}
	if j.Summary == "" && j.SummaryRequested {
		if auxiliaryLoading(j) {
			return indentBlock(muted.Render("Summary ...")), true
		}
		if j.Error != "" {
			text = j.Error
		}
	}
	if text == "" {
		return "", false
	}
	return indentBlock(muted.Render("Summary") + "\n" + markdownView(text, max(1, m.view.Width-2))), false
}
func (m *model) suggestionGhost() string {
	if m.input.Value() != "" {
		return ""
	}
	j, s := m.auxiliaryJob(), m.current()
	if j != nil && s != nil && j.Run == s.RunId && s.State == "idle" && len(m.pendingInputs[s.Id]) == 0 {
		for _, e := range m.events[s.Id] {
			if e.Kind == "input" && e.Seq > j.Turn {
				return ""
			}
		}
		if auxiliaryLoading(j) && j.SuggestionRequested {
			return "Suggestion " + auxiliaryDots(m.pulse+spinnerKeyPhase(j.ID))
		}
		if j.Status == "failed" && j.SuggestionRequested && j.Error != "" {
			return "Suggestion · " + safeText(j.Error)
		}
	}
	return m.suggestion()
}
func (m *model) auxiliaryCommand(text string) tea.Cmd {
	fields := strings.Fields(text)
	task := "summary"
	if fields[0] == "/suggest" {
		task = "suggestion"
	}
	if len(fields) > 2 || len(fields) == 2 && fields[1] != "on" && fields[1] != "off" {
		m.notice = "Usage: " + fields[0] + " [on|off]"
		return nil
	}
	s := m.current()
	if s == nil {
		m.notice = "Select a session first"
		return nil
	}
	key := m.connectionRef() + "/" + s.Id
	if m.auxiliaryPending[key] {
		return nil
	}
	r := auxiliary.Request{Action: "session", Session: s.Id, Task: task}
	if len(fields) == 2 {
		enabled := fields[1] == "on"
		r.Enabled = &enabled
	} else {
		cfg, known := m.auxiliaryConfigs[key]
		enabled := known && (task == "summary" && cfg.Summary || task == "suggestion" && cfg.Suggestion)
		if !enabled {
			if s.State != "idle" || len(m.pendingInputs[s.Id]) > 0 {
				m.notice = "Wait for the final response"
				return nil
			}
			if old := m.auxiliaryJob(); auxiliaryLoading(old) {
				if task == "summary" && old.SummaryRequested || task == "suggestion" && old.SuggestionRequested {
					return nil
				}
				queued := *old
				if task == "summary" {
					queued.SummaryRequested = true
				} else {
					queued.SuggestionRequested = true
				}
				m.auxiliaryJobs[key] = &queued
				m.render()
			} else {
				// Immediate presentation while the server validates/fetches the
				// source. The turn to attach to is the newest response that
				// carries its turn's metrics: that is what completion means in
				// rows, and it is the row the summary will hang under.
				rows := m.rows[s.Id]
				for i := len(rows) - 1; i >= 0; i-- {
					e := rows[i]
					if e.Kind == "input" {
						break
					}
					if e.Kind == "assistant" && e.RunId == s.RunId && len(e.GetResponse().GetCompletionJson()) > 0 {
						j := &auxiliary.Job{ID: "pending", Run: e.RunId, Turn: e.Seq, Response: e.Seq, Status: "queued", SummaryRequested: task == "summary", SuggestionRequested: task == "suggestion"}
						if old := m.auxiliaryJob(); old != nil && auxiliaryTurnRow(old.Response, old.Turn) == e.Seq && old.Run == e.RunId {
							if task != "summary" {
								j.Summary = old.Summary
							}
							if task != "suggestion" {
								j.Suggestion = old.Suggestion
							}
						}
						if m.auxiliaryJobs == nil {
							m.auxiliaryJobs = map[string]*auxiliary.Job{}
						}
						m.auxiliaryJobs[key] = j
						m.render()
						break
					}
				}
			}
		}
	}
	if m.auxiliaryVersions == nil {
		m.auxiliaryVersions = map[string]uint64{}
	}
	if m.auxiliaryPending == nil {
		m.auxiliaryPending = map[string]bool{}
	}
	m.auxiliaryVersions[key]++
	m.auxiliaryPending[key] = true
	return m.auxiliaryRequest(r)
}

func (m *model) titleCommand(text string) tea.Cmd {
	s := m.current()
	if s == nil {
		m.notice = "Select a session first"
		return nil
	}
	r := auxiliary.Request{Action: "title", Session: s.Id}
	args := strings.TrimSpace(strings.TrimPrefix(text, "/title"))
	if args != "" {
		if !strings.HasPrefix(args, "set ") || strings.TrimSpace(strings.TrimPrefix(args, "set ")) == "" {
			m.notice = "Usage: /title or /title set <title>"
			return nil
		}
		r.Text = strings.TrimSpace(strings.TrimPrefix(args, "set "))
	}
	m.input.Reset()
	m.resize()
	return m.auxiliaryRequest(r)
}

// auxiliaryTurnRow is the row a turn's auxiliary output hangs under: its final
// answer when one was recorded, and otherwise the turn itself -- which only
// still appears for work recorded before responses were named.
func auxiliaryTurnRow(response, turn uint64) uint64 {
	if response > 0 {
		return response
	}
	return turn
}
