// Package eventview is a journal record as a reader sees it.
//
// It is here rather than in eventwire because eventwire is reached from the
// WASM sandbox and this is not: a record comes from internal/core, which locks
// files and so cannot be built for js/wasm. The sandbox serves the reading
// projection from records it already has in the shape a reader wants, which is
// why it never needs this direction.
package eventview

import (
	"encoding/json"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/agentview"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/historypolicy"
)

// FromCore is a journal record as a reader sees it. Two kinds are rewritten
// rather than passed through, which is why this is a conversion and not a field
// copy: a history checkpoint becomes the boundary a client can show, and a raw
// background frame becomes the background event derived from it. It lives here
// so that the store a session writes and the server that reads it apply the
// same rules -- there is one view of a record, not one per caller.
func FromCore(e core.Event) *api.Event {
	if e.Kind == core.HistoryCheckpointKind {
		e.Kind = core.HistoryTrimmedKind
		e.Text = "Earlier display history was removed by the size limit."
		e.Payload, _ = json.Marshal(core.HistoryBoundary{Through: e.Seq})
	}

	if e.Kind == "raw" && agentview.IsBackgroundEvent(e.Raw) {
		e.Kind, e.Payload = "background", e.Raw
	}
	v := &api.Event{SessionId: e.SessionID, RunId: e.RunID, Seq: e.Seq, TimeMs: e.TimeMS, Kind: e.Kind, Text: e.Text, RequestId: e.RequestID, Payload: e.Payload}
	if r := e.Response; r != nil {
		v.Response = &api.ResponseMetadata{Model: r.Model, Effort: r.Effort, ModelSource: r.ModelSource, EffortSource: r.EffortSource, TurnId: r.TurnID, Phase: r.Phase, CompletionJson: []byte(r.CompletionJSON)}
	}
	if a := e.Agent; a != nil {
		v.Agent = &api.EventAgent{Id: a.ID, Type: a.Type}
	}
	if len(e.ToolSummary) > 0 {
		var t api.ToolSummary
		if json.Unmarshal(e.ToolSummary, &t) == nil {
			v.ToolSummary = &t
		}
	}
	for _, m := range Missing(e) {
		v.Unavailable = append(v.Unavailable, &api.UnavailableContent{Category: m.Category, Field: m.Field, State: m.State, Bytes: m.Bytes, AtMs: m.AtMS})
	}
	return v
}

// Missing is what of a record a reader cannot have.
//
// Records written before this was recorded hold none of it, and one kind of them
// did lose something: the provider's own lines, whose payload was emptied and
// whose place was kept. The supervisor records no empty line, so an empty one is
// such a place. How much it held is not known any more.
func Missing(e core.Event) []core.Missing {
	if e.Kind == "raw" && len(e.Raw) == 0 && len(e.Missing) == 0 {
		return []core.Missing{{Category: string(historypolicy.CategoryProviderStream), Field: "raw", State: string(historypolicy.AvailabilityExpired)}}
	}
	return e.Missing
}
