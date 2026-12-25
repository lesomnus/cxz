package sessionattention

import (
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/agentview"
)

// Waiting says what a session's agent is blocked on a person for: "question",
// "approval", or nothing. A request the saved permission policy answers by
// itself is not one, nor is one left behind by a run that has ended.
func Waiting(s *api.Session) string {
	switch s.GetState() {
	case "idle", "working", "waiting_input":
	default:
		return ""
	}
	waiting := ""
	for _, p := range s.GetPending() {
		if p == nil || p.RunId != "" && p.RunId != s.RunId {
			continue
		}
		if agentview.QuestionRequest(p.Text, p.Payload) {
			return "question"
		}
		if s.PermissionMode == "full" && agentview.AutomaticApproval(p.Text, p.Payload) {
			continue
		}
		waiting = "approval"
	}
	return waiting
}
