package conversation

import (
	"slices"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/historypolicy"
)

// The raw view leaves out a line with nothing in it. Asked for by number, or
// searched for in vain, the reader is told which kind of nothing it is.
func TestRawViewSaysWhyThereIsNothing(t *testing.T) {
	f := setup(t)
	if _, err := f.log.Append(core.Event{SessionID: f.target.RuntimeID, Kind: "raw", TimeMS: 1}); err != nil {
		t.Fatal(err)
	}
	f.add(t, "assistant", "hello", nil)
	payload := []byte(`{"generation":1,"categories":{"provider_reply":{"storage":"off"}}}`)
	if _, err := f.log.Append(core.Event{SessionID: f.target.RuntimeID, Kind: historypolicy.AppliedKind, TimeMS: 1, Payload: payload}); err != nil {
		t.Fatal(err)
	}
	r, err := f.store.Read(t.Context(), Query{Session: "seal", View: "raw", Seqs: []uint64{1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.UnavailableSeqs, []uint64{1, 2}) || len(r.Unavailable) != 1 || r.Unavailable[0] != (Unavailable{Seq: 1, Category: "provider_stream", Field: "raw", State: "expired"}) {
		t.Fatalf("%+v", r)
	}
	r, err = f.store.Search(t.Context(), Query{Session: "seal", View: "raw", Query: "anything"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.Message, "after seq 3 was not recorded") || !strings.Contains(r.Message, "1 provider lines were removed") {
		t.Fatal(r.Message)
	}
	// None of which is a matter of the conversation.
	if r, err = f.store.Read(t.Context(), Query{Session: "seal"}); err != nil || r.Message != "" || len(r.Bodies) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
}
