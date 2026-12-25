package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/lesomnus/cxz/internal/agentview"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/historypolicy"
)

// recording is the policy this session records under. Until it is applied
// everything is recorded.
type recording struct {
	policy *historypolicy.RecordPolicy
	// noted is the policy the conversation last said it was recorded under.
	noted      []byte
	generation int
}

func (r *recording) off(c historypolicy.Category) bool {
	return r.policy != nil && r.policy.Storage(c) == historypolicy.StorageOff
}

// restore takes up the count from what the conversation holds.
func (r *recording) restore(e core.Event) {
	var applied historypolicy.Applied
	if json.Unmarshal(e.Payload, &applied) != nil {
		return
	}
	r.generation = applied.Generation
	applied.Generation = 0
	r.noted, _ = json.Marshal(applied)
}

// applyRecording takes the installation's policy for what is recorded from here
// on, and records that it did when it is not the one already in force. What was
// recorded before is not touched. A policy that cannot be read leaves the one in
// force, and the defaults when there is none. Called under mu, between batches.
func (s *Supervisor) applyRecording(root string) {
	p, err := historypolicy.Load(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "history policy:", err)
		if s.recording.policy != nil {
			return
		}
		p = historypolicy.Policy{}
	}
	if err == nil && p.ApplyToExisting && !p.Disabled && s.log.Overall() {
		if err := s.log.LimitCategories(context.Background()); err != nil {
			fmt.Fprintln(os.Stderr, "history policy:", err)
		}
	}
	next := p.Records().InForce()
	s.recording.policy = &next
	applied := historypolicy.Applied{RecordPolicy: next, Overall: s.log.Overall()}
	b, err := json.Marshal(applied)
	if err != nil || bytes.Equal(b, s.recording.noted) {
		return
	}
	s.recording.noted = b
	s.recording.generation++
	applied.Generation = s.recording.generation
	s.event(historypolicy.AppliedKind, "", "", applied, nil)
}

// recordRaw records one line as the provider sent it, unless its category is
// turned off, and answers whether it did. Nothing is left in its place: the
// policy record says why there is nothing to find.
//
// Claude reports background work only on such lines, and the view of it is made
// from them. Those are recorded as the background events a reader sees them as.
func (s *Supervisor) recordRaw(raw []byte) bool {
	c := historypolicy.Classify(historypolicy.Record{Kind: "raw", RawBody: raw})
	if !s.recording.off(c) {
		s.event("raw", "", "", nil, raw)
		return true
	}
	if agentview.IsBackgroundEvent(raw) {
		s.event("background", "", "", json.RawMessage(raw), nil)
	}
	return false
}
