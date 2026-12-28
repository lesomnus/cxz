//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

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
}

func (s *resourcesStub) Resources(context.Context, *resource.ProjectResourcesRequest) (*resource.ProjectResources, error) {
	if s.view == nil {
		return nil, status.Error(codes.FailedPrecondition, "CPU and memory settings are for projects on Kubernetes")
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
	for _, want := range []string{"requests.memory", "inherited", "PodTemplate size", "250m", "limits.nvidia.com/gpu", "8Gi (LimitRange)", "until it is made again"} {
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
	stub.view = nil
	if got := xlitest.Run(t, newRoot(root), "project", "resources", "web"); got.Err == nil || !strings.Contains(got.Err.Error(), "on Kubernetes") {
		t.Fatal(got.Err)
	}
}
