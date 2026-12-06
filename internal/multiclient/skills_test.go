package multiclient

import (
	"context"
	"testing"

	"github.com/lesomnus/cxz/api"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type skillDaemon struct {
	daemon
	project string
	name    string
	enabled bool
	calls   []string
}

func (d *skillDaemon) ResolveSkills(_ context.Context, in *api.SkillsInput, _ ...grpc.CallOption) (*api.SkillsReply, error) {
	d.calls, d.project = append(d.calls, "resolve"), in.Project
	return &api.SkillsReply{}, nil
}

func (d *skillDaemon) SetSkillActivation(_ context.Context, in *api.SkillActivationInput, _ ...grpc.CallOption) (*api.SkillActivationRecord, error) {
	d.calls = append(d.calls, "activate")
	d.project, d.name, d.enabled = in.Project+in.Session, in.Skill, in.Enabled
	return &api.SkillActivationRecord{}, nil
}

func (d *skillDaemon) SetSkillEnabled(_ context.Context, in *api.SkillEnabledInput, _ ...grpc.CallOption) (*api.SkillRecord, error) {
	d.calls = append(d.calls, "set-default")
	d.name, d.enabled = in.Name, in.Enabled
	return &api.SkillRecord{}, nil
}

// The project -- or the session -- says which installation's library is being
// changed, read from a field rather than parsed out of a payload, and the
// caller's own request is left intact because it may have to be retried.
func TestASkillDecisionRoutesByItsScope(t *testing.T) {
	for _, in := range []*api.SkillActivationInput{
		{Project: "b::P", Skill: "review", Enabled: true},
		{Session: "b::S", Skill: "review", Enabled: true},
	} {
		a, b := &skillDaemon{}, &skillDaemon{}
		c := New(t.Context(), []Source{{Name: "a", Client: a}, {Name: "b", Client: b}}, "a")
		if _, err := c.SetSkillActivation(t.Context(), in); err != nil {
			t.Fatal(err)
		}
		c.Close()
		if len(a.calls) != 0 || (b.project != "P" && b.project != "S") || b.name != "review" || !b.enabled {
			t.Fatal("wrong installation, scope or value", a.calls, b.project, b.name, b.enabled)
		}
		if in.Project != "b::P" && in.Session != "b::S" {
			t.Fatal("the caller's request was mutated:", in)
		}
	}
}

// A default has no project to follow, so it goes to the connection being
// looked at. Naming one anyway would mean an installation's default being set
// on whichever installation a project happens to belong to.
func TestSkillDefaultFollowsTheSelectedConnection(t *testing.T) {
	a, b := &skillDaemon{}, &skillDaemon{}
	c := New(t.Context(), []Source{{Name: "a", Client: a}, {Name: "b", Client: b}}, "b")
	defer c.Close()
	if _, err := c.SetSkillEnabled(t.Context(), &api.SkillEnabledInput{Name: "review", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if len(a.calls) != 0 || b.name != "review" || !b.enabled {
		t.Fatal("a default did not follow the selected connection", a.calls, b.name)
	}
}

// Delivery runs from a manager to a project container. A frontend connection is
// on the far side of that, so it says so rather than reaching for a manager
// that would deliver to itself.
func TestSyncSkillsIsNotAFrontendCall(t *testing.T) {
	c := New(t.Context(), []Source{{Name: "a", Client: &skillDaemon{}}}, "a")
	defer c.Close()
	if _, err := c.SyncSkills(t.Context(), &api.SyncSkillsInput{}); status.Code(err) != codes.Unimplemented {
		t.Fatal(err)
	}
}
