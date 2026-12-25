package eventview

import (
	"testing"

	"github.com/lesomnus/cxz/internal/core"
)

// A provider line emptied before removal was recorded is read as removed, of a
// size nobody knows any more. Anything else that is empty was empty.
func TestAnEmptyLineIsOneThatWasRemoved(t *testing.T) {
	got := FromCore(core.Event{Kind: "raw", Seq: 1}).Unavailable
	if len(got) != 1 || got[0].State != "expired" || got[0].Field != "raw" || got[0].Bytes != 0 {
		t.Fatal(got)
	}
	for _, e := range []core.Event{{Kind: "raw", Raw: []byte("{}")}, {Kind: "tool_result"}, {Kind: "assistant"}} {
		if got := FromCore(e).Unavailable; len(got) != 0 {
			t.Fatal(e.Kind, got)
		}
	}
	e := FromCore(core.Event{Kind: "tool_result", Missing: []core.Missing{{Category: "work_detail", Field: "text", State: "expired", Bytes: 3, AtMS: 4}}})
	if len(e.Unavailable) != 1 || e.Unavailable[0].Bytes != 3 || e.Unavailable[0].AtMs != 4 {
		t.Fatal(e.Unavailable)
	}
}
