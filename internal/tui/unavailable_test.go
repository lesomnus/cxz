package tui

import (
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
)

func TestToolDetailsSayWhatIsGone(t *testing.T) {
	call := &api.Event{RunId: "r", RequestId: "q", Seq: 3, Kind: "tool_call", Text: "Bash"}
	result := &api.Event{RunId: "r", RequestId: "q", Seq: 4, Kind: "tool_result", Unavailable: []*api.UnavailableContent{{Category: "work_detail", Field: "text", State: "expired", Bytes: 2_000_000}}}
	got := toolDetailsReport(call, []*api.Event{call, result})
	if !strings.Contains(got, "event 4 · text (work_detail, ") || !strings.Contains(got, "removed by the history storage limit") {
		t.Fatal(got)
	}
	if got = toolDetailsReport(call, []*api.Event{call}); strings.Contains(got, "storage limit") {
		t.Fatal(got)
	}
}
