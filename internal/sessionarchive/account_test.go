package sessionarchive_test

import (
	"context"
	"testing"

	"github.com/lesomnus/cxz/internal/sessionarchive"
	"github.com/lesomnus/cxz/internal/supervisor"
	"github.com/lesomnus/cxz/resource"
)

// The account reads before the events, because the side restoring has to make
// it exist before anything creates it unpinned. An archive that puts it after
// them is refused rather than quietly ignored.
func TestArchiveAccountComesBeforeTheConversation(t *testing.T) {
	sessionarchive.Replay = supervisor.Replay
	source, session, events := sourceInstallation(t, "claude")
	var frames []*resource.Archive
	if err := sessionarchive.Write(context.Background(), source, session, supervisor.Replay(events), events, archivedAccount(), func(f *resource.Archive) error {
		frames = append(frames, f)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var order []int
	for _, f := range frames {
		order = append(order, int(f.WhichPart()))
	}
	if order[0] != int(resource.Archive_Header_case) || order[1] != int(resource.Archive_Account_case) {
		t.Fatal("the account does not read between the header and the conversation", order[:2])
	}
	seenEvents := false
	for _, part := range order {
		if part == int(resource.Archive_Events_case) {
			seenEvents = true
		}
		if part == int(resource.Archive_Account_case) && seenEvents {
			t.Fatal("the account arrived after the conversation")
		}
	}

	read := sessionarchive.NewRead()
	read.Stage(t.TempDir() + "/staged")
	// Out of order on purpose: header, events, then the account.
	if err := read.Frame(context.Background(), frames[0]); err != nil {
		t.Fatal(err)
	}
	for _, f := range frames {
		if f.WhichPart() == resource.Archive_Events_case {
			if err := read.Frame(context.Background(), f); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if err := read.Frame(context.Background(), frames[1]); err == nil {
		t.Fatal("an account after the conversation was accepted")
	}
}
