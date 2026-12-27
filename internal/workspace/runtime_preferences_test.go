package workspace

import (
	"context"
	"errors"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/internal/skillconfig/skilltest"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type runtimeClient struct {
	api.SessionsClient
	skilltest.Runtime
	skillErr, mcpErr error
}

func (c *runtimeClient) FileMappings(_ context.Context, _ *api.FileMappingsInput, _ ...grpc.CallOption) (*api.Receipt, error) {
	return &api.Receipt{}, nil
}

func (c *runtimeClient) OfferSkills(_ context.Context, _ skillconfig.Offer) ([]string, error) {
	return nil, c.skillErr
}

func (c *runtimeClient) SyncMcpServers(_ context.Context, _ *api.SyncMcpServersInput, _ ...grpc.CallOption) (*api.Receipt, error) {
	return &api.Receipt{}, c.mcpErr
}

func TestARefusedPreferenceBlocksTheAgentStart(t *testing.T) {
	m := skillManager(t, t.TempDir())
	for _, refusal := range []error{
		status.Error(codes.FailedPrecondition, "policy refused"),
		status.Error(codes.Unimplemented, "unavailable delivery method"),
		errors.New("connection reset"),
	} {
		for _, client := range []*runtimeClient{{skillErr: refusal}, {mcpErr: refusal}} {
			if err := m.syncRuntimePreferences(t.Context(), client, "project"); !errors.Is(err, refusal) {
				t.Fatalf("preference push returned %v, want %v", err, refusal)
			}
		}
	}
}
