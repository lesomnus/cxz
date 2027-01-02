package websandbox

import (
	"testing"
	"time"

	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func TestForkCopiesSettingsAndHistoryButKeepsIndependentSessions(t *testing.T) {
	for _, id := range []string{"session-1", "session-2"} {
		t.Run(id, func(t *testing.T) {
			s := New(1, time.Millisecond)
			defer s.Close()
			x := &Sessions{S: s}
			source, _ := s.find(ref(id))
			request := resource.SessionForkRequest_builder{Ref: ref(id), RunId: proto.String(source.value.GetStatus().GetRunId()), ClientId: proto.String("fork-preview")}.Build()
			original := proto.Clone(source.value)
			child, err := x.Fork(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			if child.GetRuntimeId() == source.value.GetRuntimeId() || child.GetAlias() == source.value.GetAlias() || child.GetAgent() != source.value.GetAgent() || child.GetName() != source.value.GetName() || child.GetModel() != source.value.GetModel() || !proto.Equal(child.GetProject(), source.value.GetProject()) {
				t.Fatal("wrong fork identity/settings", child)
			}
			if child.GetStatus().GetState() != "stopped" || child.GetStatus().GetRunId() != "" || child.GetStatus().GetVendorId() != "" {
				t.Fatal("fork started a run", child)
			}
			again, err := x.Fork(t.Context(), request)
			if err != nil || again.GetRuntimeId() != child.GetRuntimeId() {
				t.Fatal("duplicate fork", again, err)
			}
			st, _ := s.find(ref(child.GetRuntimeId()))
			if len(st.events) != len(source.events)+1 || !proto.Equal(st.events[1], source.events[1]) || st.effort != source.effort {
				t.Fatal("history or effort missing")
			}
			started, err := x.Start(t.Context(), resource.SessionControl_builder{Ref: ref(child.GetRuntimeId())}.Build())
			if err != nil || started.GetStatus().GetRunId() == "" || started.GetStatus().GetVendorId() == "" || started.GetStatus().GetState() != "idle" {
				t.Fatal("could not start the copied session", started, err)
			}
			st.events[1].SetText("child-only")
			if source.events[1].GetText() == "child-only" || !proto.Equal(source.value, original) {
				t.Fatal("fork mutated parent")
			}
			source.value.GetStatus().SetState("working")
			request.SetClientId("another-fork")
			if _, err := x.Fork(t.Context(), request); status.Code(err) != codes.FailedPrecondition {
				t.Fatal("forked in-flight turn", err)
			}
		})
	}
}

// What the dialog asks for, as the dialog's own placeholders describe it: an
// answer given is used, and one left out is the server's to fill in.
func TestForkTakesTheNameProjectAndAliasItIsGiven(t *testing.T) {
	s := New(1, time.Millisecond)
	defer s.Close()
	x := &Sessions{S: s}
	source, _ := s.find(ref("session-1"))
	run := source.value.GetStatus().GetRunId()
	elsewhere := s.projects[1]
	request := resource.SessionForkRequest_builder{
		Ref: ref("session-1"), RunId: proto.String(run), ClientId: proto.String("asked"),
		Project: resource.ProjectRef_builder{Alias: proto.String(elsewhere.GetAlias())}.Build(),
		Account: resource.AccountRef_builder{Alias: proto.String("work")}.Build(),
		Name:    proto.String("Second direction"), Alias: proto.String("juniper"),
	}.Build()
	if _, err := x.Fork(t.Context(), request); status.Code(err) != codes.FailedPrecondition {
		t.Fatal("forked a running session into another project", err)
	}
	source.value.GetStatus().SetState("stopped")
	child, err := x.Fork(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if child.GetName() != "Second direction" || child.GetAlias() != "juniper" || child.GetProject().GetAlias() != elsewhere.GetAlias() {
		t.Fatal("fork ignored what it was asked for", child)
	}
	if source.value.GetProject().GetAlias() == elsewhere.GetAlias() {
		t.Fatal("fork moved the parent")
	}
	bad := resource.SessionForkRequest_builder{
		Ref: ref("session-1"), RunId: proto.String(run), ClientId: proto.String("bad-alias"),
		Alias: proto.String("No"),
	}.Build()
	if _, err := x.Fork(t.Context(), bad); status.Code(err) != codes.InvalidArgument {
		t.Fatal("took an alias no address can hold", err)
	}
	lonely := resource.SessionForkRequest_builder{
		Ref: ref("session-1"), RunId: proto.String(run), ClientId: proto.String("lonely-project"),
		Project: resource.ProjectRef_builder{Alias: proto.String(elsewhere.GetAlias())}.Build(),
	}.Build()
	if _, err := x.Fork(t.Context(), lonely); status.Code(err) != codes.InvalidArgument {
		t.Fatal("placed a child where it has no account", err)
	}
}
