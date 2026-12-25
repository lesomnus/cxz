package eventwire

import (
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/resource"
)

func ToResource(e *api.Event) *resource.SessionEvent {
	v := resource.SessionEvent_builder{RunId: e.RunId, Seq: e.Seq, TimeMs: e.TimeMs, Kind: e.Kind, Text: e.Text, RequestId: e.RequestId, Payload: e.Payload}.Build()
	if r := e.Response; r != nil {
		v.SetResponse(resource.ResponseMetadata_builder{Model: r.Model, Effort: r.Effort, ModelSource: r.ModelSource, EffortSource: r.EffortSource, TurnId: r.TurnId, Phase: r.Phase, CompletionJson: r.CompletionJson}.Build())
	}
	if a := e.Agent; a != nil {
		v.SetAgent(resource.EventAgent_builder{Id: a.Id, Type: a.Type}.Build())
	}
	if t := e.ToolSummary; t != nil {
		var files []*resource.ToolFileSummary
		for _, f := range t.Files {
			files = append(files, resource.ToolFileSummary_builder{Path: f.Path, MovePath: f.MovePath, Action: f.Action, Added: f.Added, Removed: f.Removed, Lines: f.Lines, Measure: f.Measure, PerMatch: f.PerMatch}.Build())
		}
		v.SetToolSummary(resource.ToolSummary_builder{Name: t.Name, Shell: t.Shell, Command: t.Command, State: t.State, Files: files, OmittedFiles: t.OmittedFiles, Kind: t.Kind, Description: t.Description, McpServer: t.McpServer}.Build())
	}
	for _, m := range e.Unavailable {
		v.SetUnavailable(append(v.GetUnavailable(), resource.UnavailableContent_builder{Category: m.Category, Field: m.Field, State: m.State, Bytes: m.Bytes, AtMs: m.AtMs}.Build()))
	}
	return v
}
func FromResource(id string, e *resource.SessionEvent) *api.Event {
	v := &api.Event{SessionId: id, RunId: e.GetRunId(), Seq: e.GetSeq(), TimeMs: e.GetTimeMs(), Kind: e.GetKind(), Text: e.GetText(), RequestId: e.GetRequestId(), Payload: e.GetPayload()}
	if r := e.GetResponse(); r != nil {
		v.Response = &api.ResponseMetadata{Model: r.GetModel(), Effort: r.GetEffort(), ModelSource: r.GetModelSource(), EffortSource: r.GetEffortSource(), TurnId: r.GetTurnId(), Phase: r.GetPhase(), CompletionJson: r.GetCompletionJson()}
	}
	if a := e.GetAgent(); a != nil {
		v.Agent = &api.EventAgent{Id: a.GetId(), Type: a.GetType()}
	}
	if t := e.GetToolSummary(); t != nil {
		var files []*api.ToolFileSummary
		for _, f := range t.GetFiles() {
			files = append(files, &api.ToolFileSummary{Path: f.GetPath(), MovePath: f.GetMovePath(), Action: f.GetAction(), Added: f.GetAdded(), Removed: f.GetRemoved(), Lines: f.GetLines(), Measure: f.GetMeasure(), PerMatch: f.GetPerMatch()})
		}
		v.ToolSummary = &api.ToolSummary{Name: t.GetName(), Shell: t.GetShell(), Command: t.GetCommand(), State: t.GetState(), Files: files, OmittedFiles: t.GetOmittedFiles(), Kind: t.GetKind(), Description: t.GetDescription(), McpServer: t.GetMcpServer()}
	}
	for _, m := range e.GetUnavailable() {
		v.Unavailable = append(v.Unavailable, &api.UnavailableContent{Category: m.GetCategory(), Field: m.GetField(), State: m.GetState(), Bytes: m.GetBytes(), AtMs: m.GetAtMs()})
	}
	return v
}
