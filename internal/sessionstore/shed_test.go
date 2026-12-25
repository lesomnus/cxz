package sessionstore

import (
	"context"
	"testing"

	"github.com/lesomnus/cxz/internal/core"
)

func TestShedIsBoundedAndResumes(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	log, err := OpenLog(ctx, dir, "session")
	if err != nil {
		t.Fatal(err)
	}
	var batch []core.Event
	for range 6 {
		batch = append(batch, core.Event{SessionID: "session", RunID: "run", Kind: "raw", Raw: []byte("payload")})
	}
	if _, err = log.AppendBatch(batch); err != nil {
		t.Fatal(err)
	}
	for i, want := range []struct {
		freed int64
		more  bool
	}{{14, true}, {14, true}, {7, false}, {0, false}} {
		freed, more, err := log.Shed(5, 2)
		if err != nil || freed != want.freed || more != want.more {
			t.Fatal("pass", i, freed, more, err)
		}
	}
	if log.RawBytes() != 7 {
		t.Fatal("raw bytes", log.RawBytes())
	}
	if err = log.Close(); err != nil {
		t.Fatal(err)
	}
	// A rewrite that did not commit leaves memory saying what the file says.
	if _, _, err = log.Shed(6, 2); err == nil {
		t.Fatal("shed a closed store")
	}
	if log.RawBytes() != 7 || len(log.All()[5].Raw) != 7 {
		t.Fatal("a failed shed forgot the payload")
	}
	log, err = OpenLog(ctx, dir, "session")
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	if log.RawBytes() != 7 || len(log.All()) != 6 {
		t.Fatal("reopened", log.RawBytes(), len(log.All()))
	}
}
