package webui

import (
	"context"
	"time"

	"github.com/lesomnus/cxz/resource"
)

func (f *browserFixture) Models(_ context.Context, r *resource.SessionModelsRequest) (*resource.SessionModelsReply, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var latest *resource.SessionEvent
	for _, e := range f.events {
		if e.GetKind() == "models" {
			latest = e
		}
	}
	out := resource.SessionModelsReply_builder{}.Build()
	// As the runtime does: the reply carries what is already known, and what the
	// agent answers arrives on its own as an event.
	if r.GetRefresh() {
		f.events = append(f.events, resource.SessionEvent_builder{Seq: uint64(10 + len(f.events)), RunId: r.GetRunId(), TimeMs: time.Now().UnixMilli(), Kind: "models", Text: "catalog", Payload: []byte(`{"models":[{"id":"fixture-model","efforts":["low","high"]},{"id":"fixture-mini","efforts":["low"]}],"model":"fixture-model","effort":"high","source":"initialize","applied_reported":false}`)}.Build())
		out.SetRefreshing(true)
	}
	if latest != nil {
		out.SetData(latest.GetPayload())
		out.SetRunId(latest.GetRunId())
		out.SetCatalogSeq(latest.GetSeq())
		out.SetCatalogMs(latest.GetTimeMs())
	}
	return out, nil
}
