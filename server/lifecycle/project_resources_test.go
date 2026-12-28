package lifecycle

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/payday/config"
	"google.golang.org/protobuf/proto"
)

type resourcesFixture struct {
	fixture
	changed *api.ProjectResourcesChange
	view    *api.ProjectResources
}

func (f *resourcesFixture) GetProjectResources(_ context.Context, r *api.ProjectResourcesInput) (*api.ProjectResources, error) {
	return f.view, nil
}

func (f *resourcesFixture) SetProjectResources(_ context.Context, r *api.ProjectResourcesChange) (*api.ProjectResources, error) {
	f.changed = r
	return f.view, nil
}

func TestProjectResourcesCrossTheResourceService(t *testing.T) {
	ctx := t.Context()
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "resources.db"), MaxOpenConns: 1}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f := &resourcesFixture{
		fixture: fixture{
			p: &api.Project{Id: "project", Workspace: "/work", Name: "work", State: "running"},
			s: &api.Session{Id: "session", ProjectId: "project", Workspace: "/work", Agent: "claude", Account: "work", AuthBackend: accounts.ProjectLocalOAuth, State: "idle", RunId: "run"},
		},
		view: &api.ProjectResources{
			Requests: &api.ProjectResourceMap{Inherited: true, Installation: map[string]string{"cpu": "1"}, Effective: map[string]*api.ProjectResourceValue{"cpu": {Value: "2", Source: api.ProjectResourceSource_PROJECT_RESOURCE_SOURCE_POD_TEMPLATE, Template: "PodTemplate size"}}, Running: map[string]string{"cpu": "1", "memory": "1Gi"}, ClusterSet: []string{"memory"}},
			Limits:   &api.ProjectResourceMap{Project: map[string]string{"memory": "4Gi"}},
			State:    api.ProjectResourcesState_PROJECT_RESOURCES_STATE_NEEDS_NEW_POD, Problem: "x", Detail: "y", Apply: api.ProjectResourcesApply_PROJECT_RESOURCES_APPLY_IN_PLACE,
		},
	}
	f.s.AuthBinding = accounts.BindingID(f.p.Id, f.s.Account, f.s.AuthBackend)
	stack, err := Build(ctx, db, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = stack.Project().List(ctx, &resource.ProjectListRequest{}); err != nil {
		t.Fatal(err)
	}
	got, err := stack.Project().Resources(ctx, resource.ProjectResourcesRequest_builder{Ref: projectRef("project")}.Build())
	if err != nil {
		t.Fatal(err)
	}
	cpu := got.GetRequests().GetEffective()["cpu"]
	if !got.GetRequests().GetInherited() || cpu.GetSource() != resource.ProjectResourceSource_PROJECT_RESOURCE_SOURCE_POD_TEMPLATE || cpu.GetTemplate() != "PodTemplate size" ||
		got.GetRequests().GetClusterSet()[0] != "memory" || got.GetLimits().GetProject()["memory"] != "4Gi" || got.GetState() != resource.ProjectResourcesState_PROJECT_RESOURCES_STATE_NEEDS_NEW_POD || got.GetProblem() != "x" || got.GetDetail() != "y" || got.GetApply() != resource.ProjectResourcesApply_PROJECT_RESOURCES_APPLY_IN_PLACE || len(got.ProtoReflect().GetUnknown()) != 0 {
		t.Fatal(got)
	}
	// A map that is not named is not changed, and an inherited one is no empty map.
	if _, err = stack.Project().SetResources(ctx, resource.ProjectSetResourcesRequest_builder{Ref: projectRef("project"), ClientId: ptr("c"), Apply: resource.ProjectResourcesApply_PROJECT_RESOURCES_APPLY_WHEN_IDLE.Enum(), Limits: resource.ProjectResourceMapChange_builder{Inherit: ptr(true)}.Build()}.Build()); err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(f.changed, &api.ProjectResourcesChange{Workspace: f.changed.Workspace, ClientId: "c", Apply: api.ProjectResourcesApply_PROJECT_RESOURCES_APPLY_WHEN_IDLE, Limits: &api.ProjectResourceMapChange{Inherit: true}}) || f.changed.Workspace == "" {
		t.Fatal(f.changed)
	}
}
