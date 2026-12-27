package lifecycle

import (
	"context"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type agentDataRuntime struct {
	*accountEraseRuntime
	reads []string
}

func (f *agentDataRuntime) Memory(_ context.Context, r *api.MemoryRequest) (*api.MemoryReply, error) {
	f.reads = append(f.reads, r.SessionId+":"+r.Path)
	return &api.MemoryReply{Data: []byte("{}")}, nil
}

func TestAgentDataRequestsAreCheckedBeforeAnythingIsAsked(t *testing.T) {
	base, _, db := accountEraseStack(t)
	f := &agentDataRuntime{accountEraseRuntime: base}
	stack, err := Build(t.Context(), db, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := "first"
	ref := resource.SessionRef_builder{RuntimeId: &id}.Build()
	ctx := t.Context()
	read := func(ref *resource.SessionRef, path string) error {
		_, err := stack.Session().ReadAgentData(ctx, resource.SessionReadAgentDataRequest_builder{Ref: ref, Path: &path}.Build())
		return err
	}
	for _, c := range []struct {
		name, want string
		err        error
	}{
		{"nothing", "ref is required", read(nil, "")},
		{"outside", "path:", read(ref, "../secrets")},
		{"hidden", "path:", read(ref, ".credentials.json")},
		{"copy nothing", "ref is required", func() error {
			_, err := stack.Session().CopyAgentData(ctx, &resource.SessionCopyAgentDataRequest{})
			return err
		}()},
		{"copy nowhere", "target is required", func() error {
			_, err := stack.Session().CopyAgentData(ctx, resource.SessionCopyAgentDataRequest_builder{Ref: ref}.Build())
			return err
		}()},
		{"copy everything", "path and target_path", func() error {
			_, err := stack.Session().CopyAgentData(ctx, resource.SessionCopyAgentDataRequest_builder{Ref: ref, Target: ref}.Build())
			return err
		}()},
	} {
		if status.Code(c.err) != codes.InvalidArgument || !strings.Contains(c.err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, c.err)
		}
	}
	if len(f.reads) != 0 {
		t.Fatal("asked anyway", f.reads)
	}
	// No path is the top of the profile.
	if err := read(ref, ""); err != nil || len(f.reads) != 1 || f.reads[0] != "first:" {
		t.Fatal(err, f.reads)
	}
}
