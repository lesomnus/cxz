package eventview

import (
	"testing"

	"github.com/lesomnus/cxz/internal/core"
)

func TestOnlyExplicitMissingContentIsReported(t *testing.T) {
	for _, e := range []core.Event{{Kind: "raw"}, {Kind: "raw", Raw: []byte("{}")}, {Kind: "tool_result"}, {Kind: "assistant"}} {
		if got := FromCore(e).Unavailable; len(got) != 0 {
			t.Fatal(e.Kind, got)
		}
	}
	e := FromCore(core.Event{Kind: "tool_result", Missing: []core.Missing{{Category: "work_detail", Field: "text", State: "expired", Bytes: 3, AtMS: 4}}})
	if len(e.Unavailable) != 1 || e.Unavailable[0].Bytes != 3 || e.Unavailable[0].AtMs != 4 {
		t.Fatal(e.Unavailable)
	}
}
