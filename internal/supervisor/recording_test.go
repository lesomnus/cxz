package supervisor

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/eventview"
	"github.com/lesomnus/cxz/internal/historypolicy"
)

func savePolicy(t *testing.T, root string, p historypolicy.Policy) {
	t.Helper()
	if err := historypolicy.Save(root, p); err != nil {
		t.Fatal(err)
	}
}

func ofKind(events []core.Event, kind string) (out []core.Event) {
	for _, e := range events {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

func set(c historypolicy.Category, storage historypolicy.Storage) historypolicy.Policy {
	return historypolicy.Policy{Categories: map[historypolicy.Category]historypolicy.CategoryPolicy{c: {Storage: storage}}}
}

// A reply is what cxz recorded something from, kept a second time. By default it
// is not, and what it said still is.
func TestRepliesAreNotRecordedUnlessAskedFor(t *testing.T) {
	const reply = `{"type":"control_response","response":{"subtype":"success","request_id":"cxz-quota","response":{"rate_limits":{"five_hour":{"utilization":12}},"session":{"big":"unread"}}}}`
	const stream = `{"type":"assistant","message":{"content":[{"type":"text","text":"hello"}]}}`
	for name, tc := range map[string]struct {
		policy historypolicy.Policy
		raw    []string
	}{
		"by default":     {historypolicy.Policy{}, []string{stream}},
		"replies wanted": {set(historypolicy.CategoryProviderReply, historypolicy.StorageDisk), []string{reply, stream}},
		"stream off":     {set(historypolicy.CategoryProviderStream, historypolicy.StorageOff), nil},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := displaySupervisor(t, "claude")
			root := t.TempDir()
			savePolicy(t, root, tc.policy)
			s.applyRecording(root)
			s.consume([]byte(reply))
			s.consume([]byte(stream))
			// An unanswered request's reply says nothing worth an event.
			s.consume([]byte(`{"type":"control_response","response":{"subtype":"success","request_id":"other"}}`))
			events := s.log.All()
			var raw []string
			for _, e := range ofKind(events, "raw") {
				raw = append(raw, string(e.Raw))
			}
			if name == "replies wanted" {
				raw = raw[:len(raw)-1]
			}
			if !slices.Equal(raw, tc.raw) {
				t.Fatalf("recorded %q", raw)
			}
			if u := ofKind(events, "usage"); len(u) != 1 || !strings.Contains(string(u[0].Payload), `"utilization":12`) || strings.Contains(string(u[0].Payload), "unread") {
				t.Fatal("quota", u)
			}
			if a := ofKind(events, "assistant"); len(a) != 1 || a[0].Text != "hello" {
				t.Fatal("answer", a)
			}
			// What was not recorded took no number either: a reader finds
			// neither an empty record nor a hole.
			for i, e := range events {
				if e.Seq != events[0].Seq+uint64(i) {
					t.Fatal("hole before", e.Seq)
				}
			}
		})
	}
}

// Claude's background work is only on its stream, so a session that does not
// record the stream has to record that much of it.
func TestBackgroundWorkSurvivesWithoutTheStream(t *testing.T) {
	const line = `{"type":"system","subtype":"task_started","task_id":"t1","is_backgrounded":true,"tool_use_id":"u1","description":"build"}`
	s, _ := displaySupervisor(t, "claude")
	root := t.TempDir()
	savePolicy(t, root, set(historypolicy.CategoryProviderStream, historypolicy.StorageOff))
	s.applyRecording(root)
	s.consume([]byte(line))
	events := s.log.All()
	last := eventview.FromCore(events[len(events)-1])
	if last.Kind != "background" || string(last.Payload) != line {
		t.Fatal(last)
	}
	state, err := s.log.Store().Background(t.Context())
	if err != nil || !state[s.snap.RunID].Tasks["t1"].Active {
		t.Fatal(state, err)
	}
}

// The conversation says from where on it was recorded under which policy, once
// per policy, and still does after its beginning is gone.
func TestTheConversationSaysWhatItWasRecordedUnder(t *testing.T) {
	s, log, root := shedFixture(t)
	s.applyRecording(root)
	s.applyRecording(root)
	shedTurns(s, 1, 10)
	savePolicy(t, root, set(historypolicy.CategoryProviderReply, historypolicy.StorageDisk))
	s.maintainHistory(root)
	applied := ofKind(log.All(), historypolicy.AppliedKind)
	if len(applied) != 2 {
		t.Fatal("policies recorded:", len(applied))
	}
	for i, want := range []historypolicy.Storage{historypolicy.StorageOff, historypolicy.StorageDisk} {
		var v historypolicy.Applied
		if err := json.Unmarshal(applied[i].Payload, &v); err != nil {
			t.Fatal(err)
		}
		if v.Generation != i+1 || v.Categories[historypolicy.CategoryProviderReply].Storage != want {
			t.Fatal(i, v.Generation, v.Categories[historypolicy.CategoryProviderReply])
		}
	}
	// An unreadable policy is not a reason to start recording differently.
	s.recording.policy.Categories[historypolicy.CategoryProviderReply] = historypolicy.CategoryPolicy{Storage: historypolicy.StorageDisk}
	if err := core.WriteJSON(root+"/history-policy.json", map[string]any{"categories": map[string]any{"control": map[string]any{"storage": "off"}}}); err != nil {
		t.Fatal(err)
	}
	s.applyRecording(root)
	if s.recording.off(historypolicy.CategoryProviderReply) {
		t.Fatal("an unreadable policy replaced the one in force")
	}
	checkpoint, err := makeHistoryCheckpoint(append(log.All(), core.Event{Seq: 1000, Kind: "state", Text: "idle"}), 0)
	if err != nil {
		t.Fatal(err)
	}
	var again recording
	for _, e := range resumeEvents([]core.Event{checkpoint}) {
		if e.Kind == historypolicy.AppliedKind {
			again.restore(e)
		}
	}
	if again.generation != 2 || string(again.noted) != string(s.recording.noted) {
		t.Fatal("the policy did not survive the trim", again.generation)
	}
}

// A receipt answers a repeated command. It does not need the command's words,
// which are in the intent beside it.
func TestAReceiptDoesNotRepeatItsCommand(t *testing.T) {
	s, _ := displaySupervisor(t, "claude")
	s.snap.State = "idle"
	command := core.Command{RunID: s.snap.RunID, ClientID: "c1", Text: "a long private prompt"}
	if _, err := s.execute("send", command); err != nil {
		t.Fatal(err)
	}
	receipts := ofKind(s.log.All(), "receipt")
	if len(receipts) != 1 || strings.Contains(string(receipts[0].Payload), "private") || strings.Contains(fmt.Sprint(s.receipts), "private") {
		t.Fatal(receipts)
	}
	if got, err := s.execute("send", command); err != nil || got.Status != "accepted" {
		t.Fatal("repeated", got, err)
	}
	if n := len(ofKind(s.log.All(), "input")); n != 1 {
		t.Fatal("delivered", n)
	}
	command.Text = "something else"
	if _, err := s.execute("send", command); err == nil {
		t.Fatal("a different command was answered with this one's receipt")
	}
	// A setting is not a message to the agent, and still can be told from one.
	if r := compactRecord(record{Op: "send", Command: core.Command{ClientID: "m", Text: "/model x"}}); !r.Setting || r.Command.Text != "" {
		t.Fatal(r)
	}
	if r := compactRecord(compactRecord(record{Op: "send", Command: core.Command{ClientID: "m", Text: "/model x"}})); !r.Setting {
		t.Fatal("compacting twice forgot what it was")
	}
}

func TestCodexRecordsNoDerivedActionsAndNoUnreadLimits(t *testing.T) {
	s, _ := displaySupervisor(t, "codex")
	s.consume([]byte(`{"method":"item/started","params":{"item":{"id":"i","type":"commandExecution","command":"ls","commandActions":[{"type":"listFiles","command":"ls"}]}}}`))
	call := ofKind(s.log.All(), "tool_call")
	if len(call) != 1 || strings.Contains(string(call[0].Payload), "commandActions") || !strings.Contains(string(call[0].Payload), `"command":"ls"`) {
		t.Fatal(call)
	}
	if got := string(onlyLimits(json.RawMessage(`{"rateLimits":{"primary":{"usedPercent":1}},"rateLimitResetCredits":{"n":1}}`))); got != `{"rateLimits":{"primary":{"usedPercent":1}}}` {
		t.Fatal(got)
	}
	if got := string(onlyLimits(json.RawMessage(`{"future":1}`))); got != `{"future":1}` {
		t.Fatal(got)
	}
}
