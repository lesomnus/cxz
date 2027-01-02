package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/lesomnus/cxz/api"
	"google.golang.org/grpc"
)

const unconfirmedText = "Delivery to the agent could not be confirmed. Inspect the conversation before sending it again."

// unconfirmedClient answers as a supervisor whose write to the agent failed.
type unconfirmedClient struct{ *recordingClient }

func (c unconfirmedClient) Send(ctx context.Context, r *api.Input, _ ...grpc.CallOption) (*api.Receipt, error) {
	_, err := c.recordingClient.Send(ctx, r)
	return &api.Receipt{Status: "delivery_unknown"}, err
}
func (c unconfirmedClient) Reply(ctx context.Context, r *api.Answer, _ ...grpc.CallOption) (*api.Receipt, error) {
	_, err := c.recordingClient.Reply(ctx, r)
	return &api.Receipt{Status: "delivery_unknown"}, err
}
func (c unconfirmedClient) Interrupt(ctx context.Context, r *api.Control, _ ...grpc.CallOption) (*api.Receipt, error) {
	_, err := c.recordingClient.Interrupt(ctx, r)
	return &api.Receipt{Status: "delivery_unknown"}, err
}

func unconfirmedModel(m *model) (*model, *recordingClient) {
	c := m.client.(*recordingClient)
	m.client = unconfirmedClient{c}
	return m, c
}

func wantUnconfirmed(t *testing.T, m *model) {
	t.Helper()
	if m.errorDialog == nil || !strings.Contains(m.errorDialog.text, unconfirmedText) {
		t.Fatalf("unconfirmed delivery was not said: notice %q", m.notice)
	}
}

func TestUnconfirmedMessageReturnsToTheComposer(t *testing.T) {
	m, c := unconfirmedModel(conversationModel())
	m.input.SetValue("is this sent?")
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	m.Update(cmd())
	wantUnconfirmed(t, m)
	if m.input.Value() != "is this sent?" || len(m.pendingInputs["s"]) != 0 {
		t.Fatal("the message was lost or still shown as sent:", m.input.Value())
	}
	if len(c.inputs) != 1 {
		t.Fatal("the message was sent again")
	}
}

func TestUnconfirmedPasteReturnsAsItsChip(t *testing.T) {
	m, c := unconfirmedModel(conversationModel())
	m.pastes = map[string]*pastedText{"[Paste fixture]": {token: "[Paste fixture]", body: "long text", owner: "s"}}
	m.input.SetValue("read [Paste fixture]")
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	m.Update(cmd())
	wantUnconfirmed(t, m)
	if m.input.Value() != "read [Paste fixture]" || len(c.inputs) != 1 || c.inputs[0].Text != "read long text" {
		t.Fatal("the draft was not kept:", m.input.Value())
	}
}

func TestUnconfirmedInterruptIsSaid(t *testing.T) {
	m, c := unconfirmedModel(conversationModel())
	m.Update(m.action("interrupt", "")())
	wantUnconfirmed(t, m)
	if len(c.interrupts) != 1 {
		t.Fatal("interrupted again")
	}
}

func TestUnconfirmedContextQueryEnds(t *testing.T) {
	m, _ := unconfirmedModel(conversationModel())
	cmd := m.contextCommand()
	report := m.report
	m.Update(cmd())
	if m.contextCapture != nil || !strings.Contains(report.context.snapshot.Note, unconfirmedText) {
		t.Fatal("the report still waits for the agent:", report.context.snapshot.Note)
	}
}

// The agent may have been told where the file is, so it stays; the secret itself
// is gone from here and its chip says so when it is sent.
func TestUnconfirmedSecretMessageKeepsItsDraft(t *testing.T) {
	m, c := unconfirmedModel(conversationModel())
	store := &fakeSecretFiles{}
	m.redactStore = store
	m.openRedact()
	m.redactKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("private-secret")})
	m.redactKey(tea.KeyMsg{Type: tea.KeyEnter})
	draft := "use " + m.input.Value()
	body := m.redactions[m.input.Value()].body
	m.input.SetValue(draft)
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	m.Update(cmd())
	wantUnconfirmed(t, m)
	if m.input.Value() != draft || len(m.pendingInputs["s"]) != 0 {
		t.Fatal("the message was lost or still shown as sent:", m.input.Value())
	}
	if len(store.deleted) != 0 || len(m.redactions) != 0 || strings.Trim(string(body), "\x00") != "" {
		t.Fatal("the file was removed or the secret was kept")
	}
	if _, cmd = m.Update(tea.KeyMsg{Type: tea.KeyCtrlS}); cmd != nil || len(c.inputs) != 1 || !strings.Contains(m.notice, "Secret expired") {
		t.Fatal("sent without its secret")
	}
}

// What the server lists says whether a request still waits, not the receipt.
func TestUnconfirmedDecisionFollowsTheServer(t *testing.T) {
	for _, waits := range []bool{true, false} {
		m, c := unconfirmedModel(conversationModel())
		request := &api.Event{RequestId: "one", RunId: "run", Text: "Bash", Payload: []byte(`{"input":{"command":"pwd"}}`)}
		m.current().Pending = []*api.Event{request}
		m.Update(m.replyApproval(request, true, "")())
		wantUnconfirmed(t, m)
		if len(m.current().Pending) != 1 {
			t.Fatal("the request was dropped before the server said so")
		}
		s := &api.Session{Id: "s", ProjectId: "p", RunId: "run", Agent: "claude", State: "waiting_input"}
		if waits {
			s.Pending = []*api.Event{request}
		}
		m.Update(listing{sessions: []*api.Session{s}})
		wantUnconfirmed(t, m)
		if (m.selectedApproval() != nil) != waits || len(c.answers) != 1 {
			t.Fatal("the request does not follow the server, or was answered again")
		}
		if waits && m.replyApproval(request, true, "") == nil {
			t.Fatal("a request that still waits cannot be answered:", m.notice)
		}
	}
}

func TestUnconfirmedAnswerKeepsTheQuestion(t *testing.T) {
	m, c := unconfirmedModel(questionModel())
	m.syncQuestion()
	d := m.questionDialog
	d.selected[0][0], d.selected[1][0], d.page = true, true, 1
	m.Update(m.questionNext()())
	wantUnconfirmed(t, m)
	if m.questionDialog != d || d.sending || !d.selected[0][0] || !strings.Contains(d.message, unconfirmedText) {
		t.Fatal("the answer was lost:", d.message)
	}
	if len(c.answers) != 1 {
		t.Fatal("answered again")
	}
	m.Update(listing{sessions: []*api.Session{{Id: "s", ProjectId: "p", RunId: "run", Agent: "claude", State: "working"}}})
	if m.questionDialog != nil {
		t.Fatal("a question the server settled is still asked")
	}
	if screen := ansi.Strip(m.View()); !strings.Contains(screen, "could not be confirmed") {
		t.Fatal("the warning left with the question:", screen)
	}
}
