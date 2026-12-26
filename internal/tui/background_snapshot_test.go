package tui

import (
	"testing"

	"github.com/lesomnus/cxz/internal/agentview"
)

func TestBackgroundSnapshotOrdering(t *testing.T) {
	m := conversationModel()
	m.storeBackgroundSnapshot("s", backgroundSnapshot{lastSeq: 20, states: map[string]*agentview.BackgroundState{"run": {Tasks: map[string]agentview.BackgroundTask{}}}})
	if m.hasActiveBackground(m.current()) {
		t.Fatal("empty snapshot has work")
	}
	m.Update(backgroundHistory{id: "s", snapshot: backgroundSnapshot{lastSeq: 10, states: map[string]*agentview.BackgroundState{"run": {Tasks: map[string]agentview.BackgroundTask{"bg": {Active: true}}}}}})
	if m.hasActiveBackground(m.current()) || m.backgroundSnapshots["s"].lastSeq != 20 {
		t.Fatal("late transcript snapshot resurrected completed background work")
	}
}
