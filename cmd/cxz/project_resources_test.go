//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/xli/xlitest"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

type resourcesStub struct {
	*allStub
	view    *resource.ProjectResources
	changes []*resource.ProjectSetResourcesRequest
	// reads answer the reads after a change, in turn.
	reads []*resource.ProjectResources
}

func (s *resourcesStub) Resources(context.Context, *resource.ProjectResourcesRequest) (*resource.ProjectResources, error) {
	if s.view == nil {
		return nil, status.Error(codes.FailedPrecondition, "CPU and memory settings are for projects on Kubernetes")
	}
	if len(s.changes) > 0 && len(s.reads) > 0 {
		s.view, s.reads = s.reads[0], s.reads[1:]
	}
	return s.view, nil
}

func (s *resourcesStub) SetResources(_ context.Context, r *resource.ProjectSetResourcesRequest) (*resource.ProjectResources, error) {
	s.changes = append(s.changes, r)
	return s.view, nil
}

func TestProjectResourcesCommand(t *testing.T) {
	value := func(v string, source resource.ProjectResourceSource, template string) *resource.ProjectResourceValue {
		return resource.ProjectResourceValue_builder{Value: &v, Source: &source, Template: &template}.Build()
	}
	stub := &resourcesStub{allStub: &allStub{items: []*resource.Project{ownedProject("web", "/work/web", "running")}}}
	stub.view = resource.ProjectResources_builder{
		State: resource.ProjectResourcesState_PROJECT_RESOURCES_STATE_DIFFERS.Enum(),
		Requests: resource.ProjectResourceMap_builder{Inherited: ptr(true), Installation: map[string]string{"cpu": "500m", "memory": "1Gi"},
			Effective: map[string]*resource.ProjectResourceValue{"cpu": value("500m", resource.ProjectResourceSource_PROJECT_RESOURCE_SOURCE_INSTALLATION, ""), "memory": value("2Gi", resource.ProjectResourceSource_PROJECT_RESOURCE_SOURCE_POD_TEMPLATE, "PodTemplate size")},
			Running:   map[string]string{"cpu": "250m"}}.Build(),
		Limits: resource.ProjectResourceMap_builder{Project: map[string]string{"cpu": "4", "memory": "8Gi", "nvidia.com/gpu": "1"}, Running: map[string]string{"memory": "8Gi"}, ClusterSet: []string{"memory"}}.Build(),
	}.Build()
	root := allProjectsCLI(t, stub)

	got := xlitest.Run(t, newRoot(root), "project", "resources", "web")
	if got.Err != nil || len(stub.changes) != 0 {
		t.Fatal(got.Err, stub.changes)
	}
	for _, want := range []string{"requests.memory", "inherited", "PodTemplate size", "250m", "limits.nvidia.com/gpu", "8Gi (LimitRange)", "--apply in-place"} {
		if !strings.Contains(got.Stdout, want) {
			t.Errorf("no %q in\n%s", want, got.Stdout)
		}
	}
	got = xlitest.Run(t, newRoot(root), "project", "resources", "--format", "json", "web")
	var out struct {
		State    string
		Requests resourceMapOutput
	}
	if err := json.Unmarshal([]byte(got.Stdout), &out); err != nil || out.State != "differs" || !out.Requests.Inherited || out.Requests.Effective["memory"].Source != "pod_template" {
		t.Fatal(err, got.Stdout)
	}

	type change = resource.ProjectResourceMapChange_builder
	for _, c := range []struct {
		args             []string
		requests, limits *resource.ProjectResourceMapChange
	}{
		// What is not named keeps its value, which is the installation's while inherited.
		{[]string{"--requests", "cpu=2"}, change{Inherit: ptr(false), Values: map[string]string{"cpu": "2", "memory": "1Gi"}}.Build(), nil},
		{[]string{"--limits", "cpu=, memory=6Gi"}, nil, change{Inherit: ptr(false), Values: map[string]string{"memory": "6Gi"}}.Build()},
		{[]string{"--requests", "inherit", "--limits", "cpu=1"}, change{Inherit: ptr(true)}.Build(), change{Inherit: ptr(false), Values: map[string]string{"cpu": "1", "memory": "8Gi"}}.Build()},
	} {
		stub.changes = nil
		if got := xlitest.Run(t, newRoot(root), append(append([]string{"project", "resources"}, c.args...), "web")...); got.Err != nil || len(stub.changes) != 1 {
			t.Fatal(c.args, got.Err, stub.changes)
		}
		if r := stub.changes[0]; !proto.Equal(r.GetRequests(), c.requests) || r.HasRequests() != (c.requests != nil) || !proto.Equal(r.GetLimits(), c.limits) || r.HasLimits() != (c.limits != nil) {
			t.Errorf("%v: %v", c.args, r)
		}
	}
	stub.changes = nil
	for flag, want := range map[string]string{"cpu": "NAME=QUANTITY", "nvidia.com/gpu=2": "only cpu and memory", "": "NAME=QUANTITY"} {
		if got := xlitest.Run(t, newRoot(root), "project", "resources", "--limits", flag, "web"); got.Err == nil || !strings.Contains(got.Err.Error(), want) || len(stub.changes) != 0 {
			t.Errorf("%q: %v", flag, got.Err)
		}
	}
	was := stub.view
	state := func(state resource.ProjectResourcesState, apply resource.ProjectResourcesApply, detail string) *resource.ProjectResources {
		return resource.ProjectResources_builder{State: &state, Apply: &apply, Detail: &detail, Requests: was.GetRequests(), Limits: was.GetLimits()}.Build()
	}
	const (
		none     = resource.ProjectResourcesApply_PROJECT_RESOURCES_APPLY_NONE
		inPlace  = resource.ProjectResourcesApply_PROJECT_RESOURCES_APPLY_IN_PLACE
		whenIdle = resource.ProjectResourcesApply_PROJECT_RESOURCES_APPLY_WHEN_IDLE
	)
	// Every state says what to do about it, and what cxz is doing.
	for i, name := range resource.ProjectResourcesState_name {
		if i == 0 {
			continue
		}
		stub.view = state(resource.ProjectResourcesState(i), none, "because")
		got := xlitest.Run(t, newRoot(root), "project", "resources", "web")
		if got.Err != nil || !strings.Contains(got.Stdout, "Reason: because") || strings.Contains(got.Stdout, "could not be told") {
			t.Errorf("%s: %v\n%s", name, got.Err, got.Stdout)
		}
	}
	for want, view := range map[string]*resource.ProjectResources{
		"replaces the pod once the project is idle":     state(resource.ProjectResourcesState_PROJECT_RESOURCES_STATE_NEEDS_NEW_POD, whenIdle, ""),
		"a new one would be refused as well":            state(resource.ProjectResourcesState_PROJECT_RESOURCES_STATE_REFUSED, whenIdle, ""),
		"tries again from time to time; --apply in-pla": state(resource.ProjectResourcesState_PROJECT_RESOURCES_STATE_NO_PERMISSION, inPlace, ""),
	} {
		stub.view = view
		if got := xlitest.Run(t, newRoot(root), "project", "resources", "web"); !strings.Contains(got.Stdout, want) {
			t.Errorf("no %q in\n%s", want, got.Stdout)
		}
	}
	// The way to apply goes with a change or alone, and an accepted one is
	// followed until the node has done it.
	resizeWait = 2 * time.Second
	for flag, want := range map[string]resource.ProjectResourcesApply{"in-place": inPlace, "when-idle": whenIdle, "now": resource.ProjectResourcesApply_PROJECT_RESOURCES_APPLY_NOW, "cancel": none} {
		stub.changes = nil
		stub.view = state(resource.ProjectResourcesState_PROJECT_RESOURCES_STATE_IN_PROGRESS, inPlace, "")
		stub.reads = []*resource.ProjectResources{stub.view, state(resource.ProjectResourcesState_PROJECT_RESOURCES_STATE_IN_STEP, none, "")}
		got := xlitest.Run(t, newRoot(root), "project", "resources", "--apply", flag, "web")
		if got.Err != nil || len(stub.changes) != 1 || stub.changes[0].GetApply() != want || stub.changes[0].HasRequests() || !strings.Contains(got.Stdout, "The pod has these.") {
			t.Fatal(flag, got.Err, stub.changes, got.Stdout)
		}
	}
	if got := xlitest.Run(t, newRoot(root), "project", "resources", "--apply", "later", "web"); got.Err == nil || !strings.Contains(got.Err.Error(), "cancel, in-place, now, when-idle") {
		t.Fatal(got.Err)
	}
	stub.view = nil
	if got := xlitest.Run(t, newRoot(root), "project", "resources", "web"); got.Err == nil || !strings.Contains(got.Err.Error(), "on Kubernetes") {
		t.Fatal(got.Err)
	}
}
