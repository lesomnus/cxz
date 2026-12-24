package sessionarchive_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/sessionarchive"
	"github.com/lesomnus/cxz/internal/supervisor"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/protobuf/proto"
)

func TestArchiveFileHoldsTheFramesItWasGiven(t *testing.T) {
	source, session, events := sourceInstallation(t, "claude")
	var file bytes.Buffer
	var sent []*resource.Archive
	w := sessionarchive.NewFileWriter(&file)
	if err := sessionarchive.Write(context.Background(), source, session, supervisor.Replay(events), events, archivedAccount(), func(f *resource.Archive) error {
		sent = append(sent, f)
		return w.Write(f)
	}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r := sessionarchive.NewFileReader(bytes.NewReader(file.Bytes()))
	for i, want := range sent {
		got, err := r.Next()
		if err != nil || !proto.Equal(want, got) {
			t.Fatal("frame", i, "did not survive the file", err)
		}
	}
	if _, err := r.Next(); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}

	read := func(body []byte) error {
		r := sessionarchive.NewFileReader(bytes.NewReader(body))
		for {
			if _, err := r.Next(); errors.Is(err, io.EOF) {
				return nil
			} else if err != nil {
				return err
			}
		}
	}
	for cut := range file.Len() {
		if read(file.Bytes()[:cut]) == nil {
			t.Fatal("a file cut at byte", cut, "was read as whole")
		}
	}
	if err := read(append(bytes.Clone(file.Bytes()), 0)); err == nil {
		t.Fatal("a file with something after its trailer was accepted")
	}

	short := sessionarchive.NewFileWriter(io.Discard)
	for _, f := range sent[:len(sent)-1] {
		if err := short.Write(f); err != nil {
			t.Fatal(err)
		}
	}
	if short.Close() == nil {
		t.Fatal("a stream that stopped early was written as a whole archive")
	}
}

// A connection takes messages of 8 MiB at the receiving end, and a batch
// counted only in events passed that with a few thousand large tool results.
func TestArchiveFramesFitAConnection(t *testing.T) {
	source, session, events := sourceInstallation(t, "claude")
	last := events[len(events)-1]
	events = events[:len(events)-1]
	for range 100 {
		events = append(events, core.Event{Kind: "tool_result", Text: strings.Repeat("x", 200<<10)})
	}
	events = append(events, last)
	for i := range events {
		events[i].SessionID, events[i].Seq = session.ID, uint64(i+1)
	}
	largest, count := 0, 0
	if err := sessionarchive.Write(context.Background(), source, session, supervisor.Replay(events), events, nil, func(f *resource.Archive) error {
		largest = max(largest, proto.Size(f))
		count += len(f.GetEvents().GetEvents())
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if largest > 2<<20 || count != len(events) {
		t.Fatal("frames of", largest, "bytes carrying", count, "of", len(events), "events")
	}
}

func TestARequestIsNamedByTheArchiveAndItsPlacement(t *testing.T) {
	source, session, events := sourceInstallation(t, "claude")
	id := func(session core.Session, events []core.Event, placement ...string) string {
		var frames []*resource.Archive
		if err := sessionarchive.Write(context.Background(), source, session, supervisor.Replay(events), events, archivedAccount(), func(f *resource.Archive) error {
			frames = append(frames, f)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return sessionarchive.RequestID(frames[0], frames[1], placement...)
	}
	first := id(session, events, "project", "name", "")
	if first != id(session, events, "project", "name", "") {
		t.Fatal("the same request has two names")
	}
	other := session
	other.Installation = "elsewhere"
	for what, got := range map[string]string{
		"another project":      id(session, events, "project-two", "name", ""),
		"an alias, not a name": id(session, events, "project", "", "name"),
		"another installation": id(other, events, "project", "name", ""),
		"a longer conversation": id(session, append(events, core.Event{SessionID: session.ID, Seq: uint64(len(events) + 1), Kind: "state", Text: "idle", RunID: "parent-run"}),
			"project", "name", ""),
	} {
		if got == first {
			t.Error("the same name was given to", what)
		}
	}
}
