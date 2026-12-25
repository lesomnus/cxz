package lifecycle

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s SessionServer) Storage(ctx context.Context, r *resource.SessionRef) (*resource.SessionStorageReply, error) {
	v, err := s.resolve(ctx, r)
	if err != nil {
		return nil, err
	}
	out, err := s.shared.runtime.SessionStorage(ctx, &api.SessionRef{Id: v.GetRuntimeId()})
	if err != nil && runtimeSessionMissing(err) {
		// One that has not run is in no runtime yet, and has written nothing.
		if awaitingFirstRun(v) {
			return resource.SessionStorageReply_builder{JournalBytes: ptr(int64(0)), ProviderBytes: ptr(int64(0)), ProfileBytes: ptr(int64(0)), TotalBytes: ptr(int64(0))}.Build(), nil
		}
		return nil, status.Error(codes.NotFound, "session not found")
	}
	if err != nil {
		return nil, err
	}
	return resource.SessionStorageReply_builder{
		JournalBytes:  &out.JournalBytes,
		ProviderBytes: &out.ProviderBytes,
		ProfileBytes:  &out.ProfileBytes,
		TotalBytes:    &out.TotalBytes,
	}.Build(), nil
}
