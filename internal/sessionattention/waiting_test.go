package sessionattention

import (
	"testing"

	"github.com/lesomnus/cxz/api"
)

func TestWaiting(t *testing.T) {
	bash := &api.Event{RunId: "run", RequestId: "1", Text: "Bash"}
	question := &api.Event{RunId: "run", RequestId: "2", Text: "AskUserQuestion"}
	old := &api.Event{RunId: "before", RequestId: "3", Text: "AskUserQuestion"}
	for name, tc := range map[string]struct {
		state, mode string
		pending     []*api.Event
		want        string
	}{
		"nothing pending":            {"working", "ask", nil, ""},
		"an approval":                {"waiting_input", "ask", []*api.Event{bash}, "approval"},
		"a question comes first":     {"waiting_input", "ask", []*api.Event{bash, question}, "question"},
		"allowed by policy":          {"working", "full", []*api.Event{bash}, ""},
		"a question under any mode":  {"waiting_input", "full", []*api.Event{bash, question}, "question"},
		"left by an earlier run":     {"working", "ask", []*api.Event{old}, ""},
		"nobody is there to hear it": {"stopped", "ask", []*api.Event{bash}, ""},
	} {
		if got := Waiting(&api.Session{State: tc.state, RunId: "run", PermissionMode: tc.mode, Pending: tc.pending}); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}
