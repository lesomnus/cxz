package conversation

import (
	"strings"
	"testing"
)

func TestOneUnreadableRecordDoesNotLoseTheRest(t *testing.T) {
	f := setup(t)
	f.store.recordLimit = 4 << 10
	f.add(t, "input", "before", nil)
	f.add(t, "assistant", "also before", nil)
	f.add(t, "input", strings.Repeat("x", 8<<10), nil)
	f.add(t, "input", "after", nil)

	r, err := f.store.Read(t.Context(), Query{Session: "seal"})
	if err != nil {
		t.Fatal(err)
	}
	var seqs []uint64
	for _, e := range r.Bodies {
		seqs = append(seqs, e.Seq)
	}
	if len(seqs) != 3 || seqs[0] != 1 || seqs[1] != 2 || seqs[2] != 4 {
		t.Fatal("records around the skipped one were lost:", seqs)
	}
	if len(r.UnreadableSeqs) != 1 || r.UnreadableSeqs[0] != 3 {
		t.Fatal("the skipped record was not named:", r.UnreadableSeqs)
	}
	// The size is the one number that says whether anything can be done about
	// it, and the limit is what it is being measured against.
	if !strings.Contains(r.Message, "seq 3") || !strings.Contains(r.Message, "record limit") {
		t.Fatal("the reply does not say what happened:", r.Message)
	}
	// It is not OversizedSeqs: that field's remedies do nothing here, so a
	// caller must not be sent to retry with output=file.
	if len(r.OversizedSeqs) != 0 {
		t.Fatal("reported as a budget overflow:", r.OversizedSeqs)
	}
	// The snapshot still reaches the last committed record, so a cursor taken
	// from this page does not stop at the hole.
	if r.SnapshotSeq != 4 {
		t.Fatal("snapshot stopped at the skipped record:", r.SnapshotSeq)
	}

	// Lookup reads the same store and used to fail outright, leaving no way
	// to learn anything about the session at all.
	v, err := f.store.Lookup(t.Context(), "seal")
	if err != nil {
		t.Fatal(err)
	}
	if v.FirstSeq != 1 || v.SnapshotSeq != 4 || len(v.UnreadableSeqs) != 1 {
		t.Fatalf("%+v", v)
	}
}
