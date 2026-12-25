package integration

import (
	"context"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/server"
	"github.com/lesomnus/cxz/internal/testwait"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectNames(t *testing.T) {
	t.Setenv("CXZ_OWNER", "")
	t.Setenv("CXZ_PROJECT_ID", "")
	root := ownedRoot(t, "cxz-names-")
	ctx := testwait.Context(t)
	var exited chan error
	start := func() func() {
		runCtx, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		exited = done
		go func() { done <- server.Run(runCtx, root, "unused", "") }()
		return func() {
			stop()
			if err := <-done; err != nil {
				t.Error(err)
			}
		}
	}
	stop := start()
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	conn, err := server.Dial(root)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := resourceclient.New(conn)
	// ready waits for the server to answer, or to have failed to start.
	ready := func() {
		t.Helper()
		var err error
		if !testwait.Until(t, func() bool {
			select {
			case failed := <-exited:
				exited <- failed
				t.Fatal("the server did not start:", failed)
			default:
			}
			_, err = client.ResolveProject(ctx, "not-yet")
			return status.Code(err) == codes.NotFound
		}) {
			t.Fatal("the server does not answer:", err)
		}
	}
	ready()
	work1 := filepath.Join(root, "one", "my-web-app")
	work2 := filepath.Join(root, "two", "my-web-app")
	for _, p := range []string{work1, work2} {
		if err = os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	p, err := client.AddProject(ctx, work1, "My Web App", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "My Web App" || p.Alias != "mwa" {
		t.Fatalf("default name/alias: %v", p)
	}
	second, err := client.AddProject(ctx, work2, "My Web App", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(second.Alias, "mwa-") || second.Alias == p.Alias {
		t.Fatalf("collision not disambiguated: %v", second)
	}
	if _, err = client.ResolveProject(ctx, "My Web App"); status.Code(err) != codes.InvalidArgument {
		t.Fatal("ambiguous name accepted", err)
	}
	newName, newAlias := "Production Web", " WEB "
	renamed, err := client.SetProject(ctx, p.Alias, &newName, &newAlias)
	if err != nil {
		t.Fatal(err)
	}
	if renamed.Name != newName || renamed.Alias != "web" || renamed.Id != p.Id {
		t.Fatalf("rename changed identity: %v", renamed)
	}
	if _, err = client.ResolveProject(ctx, "mwa"); status.Code(err) != codes.NotFound {
		t.Fatal("old alias retained", err)
	}
	duplicate := "web"
	if _, err = client.SetProject(ctx, second.Id, nil, &duplicate); status.Code(err) != codes.AlreadyExists {
		t.Fatal("duplicate alias accepted", err)
	}
	invalid := "bad alias"
	if _, err = client.SetProject(ctx, second.Id, nil, &invalid); status.Code(err) != codes.InvalidArgument {
		t.Fatal("invalid alias accepted", err)
	}
	// Concurrent callers cannot claim the same explicit alias for two projects.
	claims := make(chan error, 2)
	for _, dir := range []string{"race-one", "race-two"} {
		path := filepath.Join(root, dir)
		if err = os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		go func() { _, err := client.AddProject(ctx, path, "Concurrent", "race", ""); claims <- err }()
	}
	success, conflict := 0, 0
	for range 2 {
		err := <-claims
		if err == nil {
			success++
		} else if status.Code(err) == codes.AlreadyExists {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("alias uniqueness race: success=%d conflict=%d", success, conflict)
	}
	// API refs, not only CLI-side lookup, resolve by alias.
	svc := resource.NewProjectServiceClient(conn)
	alias := "web"
	ref := resource.ProjectRef_builder{Alias: &alias}.Build()
	got, err := svc.Get(ctx, resource.ProjectGetRequest_builder{Ref: ref}.Build())
	if err != nil || projectid.String(got.GetId()) != p.Id {
		t.Fatal("generated alias ref failed", err)
	}
	// A raw patch still cannot set operational state, nor bypass optimistic locking.
	if _, err = svc.Patch(ctx, resource.ProjectPatchRequest_builder{Ref: ref, Name: &newName}.Build()); status.Code(err) != codes.InvalidArgument {
		t.Fatal("unversioned patch accepted", err)
	}
	if _, err = svc.Patch(ctx, resource.ProjectPatchRequest_builder{Ref: ref, Status: resource.ProjectStatus_builder{ContainerState: resource.ContainerState_CONTAINER_STATE_RUNNING}.Build()}.Build()); status.Code(err) != codes.PermissionDenied {
		t.Fatal("status patch allowed", err)
	}
	stop()
	stop = nil
	stop = start()
	ready()
	if restored, err := client.ResolveProject(ctx, "web"); err != nil || restored.Id != p.Id {
		t.Fatal("name/alias did not survive restart", restored, err)
	}
	again, err := client.AddProject(ctx, work1, "", "", "")
	if err != nil || again.Alias != "web" || again.Name != newName {
		t.Fatalf("registration reset metadata: %v %v", again, err)
	}
}
