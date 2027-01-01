// Package hubtest supplies the roster services used by the hub and CLI tests.
// It runs over a loopback gRPC connection, including the watch stream.
package hubtest

import (
	"bytes"
	"context"
	"crypto/rand"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"
	"github.com/lesomnus/roster/rstr"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const AppKey = "rk_hubtest"

type Directory struct {
	pdpb.UnimplementedTokenServiceServer
	rstr.UnimplementedSyncServiceServer
	Address string
	mu      sync.Mutex
	tenant  *rstr.Tenant
	people  map[pdid.Id]*rstr.Holder
	roles   map[pdid.Id][]string
	keys    map[string]*rstr.ApiKey
	events  chan pdid.Id
}

type holders struct {
	rstr.UnimplementedHolderServiceServer
	d *Directory
}
type tenants struct {
	rstr.UnimplementedTenantServiceServer
	d *Directory
}
type keys struct {
	rstr.UnimplementedApiKeyServiceServer
	d *Directory
}

// ID stays the same across restarts of a test directory.
func ID(name string) pdid.Id {
	id := pdid.Id(uuid.NewSHA1(uuid.NameSpaceURL, []byte(name)))
	id[6] = 0x80
	return id
}

func New(t testing.TB) *Directory {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	d := &Directory{Address: l.Addr().String(), people: map[pdid.Id]*rstr.Holder{}, roles: map[pdid.Id][]string{}, keys: map[string]*rstr.ApiKey{}, events: make(chan pdid.Id, 128), tenant: rstr.Tenant_builder{Id: ID("tenant").Bytes(), Alias: "test"}.Build()}
	s := grpc.NewServer()
	rstr.RegisterTenantServiceServer(s, &tenants{d: d})
	rstr.RegisterHolderServiceServer(s, &holders{d: d})
	rstr.RegisterApiKeyServiceServer(s, &keys{d: d})
	rstr.RegisterSyncServiceServer(s, d)
	pdpb.RegisterTokenServiceServer(s, d)
	go s.Serve(l)
	t.Cleanup(s.Stop)
	return d
}

func (d *Directory) Allow(name string, methods ...string) {
	id := ID(name)
	d.mu.Lock()
	d.people[id] = rstr.Holder_builder{Id: id.Bytes(), Alias: name, Name: name, Tenant: d.tenant}.Build()
	d.roles[id] = methods
	d.mu.Unlock()
	d.events <- id
}

// Invalidate signs somebody out everywhere, which ends the keys that are
// sign-ins and no others.
func (d *Directory) Invalidate(name string) {
	id := ID(name)
	d.mu.Lock()
	d.people[id].SetDateInvalidated(timestamppb.Now())
	for raw, v := range d.keys {
		if v.GetSignIn() && bytes.Equal(v.GetHolder().GetId(), id.Bytes()) {
			delete(d.keys, raw)
		}
	}
	d.mu.Unlock()
	d.events <- id
}
func (d *Directory) Key(id pdid.Id, scope string, expires time.Time, methods ...string) (string, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	key := pdid.New(3)
	raw := "rt_" + rand.Text()
	d.keys[raw] = rstr.ApiKey_builder{Id: key.Bytes(), Name: "test", DateCreated: timestamppb.Now(), DateExpired: timestamppb.New(expires), Methods: methods, Scope: scope, Holder: rstr.Holder_builder{Id: id.Bytes()}.Build(), App: rstr.Holder_builder{Alias: "cxz"}.Build()}.Build()
	return key.String(), raw
}

// SignIn is the key a terminal's sign-in at the account app ends with.
func (d *Directory) SignIn(id pdid.Id, methods ...string) string {
	_, raw := d.Key(id, "", time.Now().Add(time.Hour), methods...)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.keys[raw].SetSignIn(true)
	return raw
}

// Suspend has somebody admitted nowhere until they are [Directory.Allow]ed again.
func (d *Directory) Suspend(name string) {
	id := ID(name)
	d.mu.Lock()
	d.people[id].SetDateDisabled(timestamppb.Now())
	d.mu.Unlock()
	d.events <- id
}

func (s *tenants) Get(ctx context.Context, req *rstr.TenantGetRequest) (*rstr.Tenant, error) {
	v := metadata.ValueFromIncomingContext(ctx, "authorization")
	if len(v) != 1 || v[0] != "Bearer "+AppKey {
		return nil, status.Error(codes.Unauthenticated, "wrong app")
	}
	return s.d.tenant, nil
}
func (s *holders) Get(ctx context.Context, req *rstr.HolderGetRequest) (*rstr.Holder, error) {
	s.d.mu.Lock()
	defer s.d.mu.Unlock()
	id, _ := pdid.From(req.GetRef().GetId())
	v := s.d.people[id]
	if v == nil {
		return nil, status.Error(codes.NotFound, "holder")
	}
	return proto.CloneOf(v), nil
}
func (s *holders) Reaches(ctx context.Context, req *rstr.HolderReachesRequest) (*rstr.HolderReachesResponse, error) {
	s.d.mu.Lock()
	defer s.d.mu.Unlock()
	id, _ := pdid.From(req.GetRef().GetId())
	return rstr.HolderReachesResponse_builder{Everywhere: s.d.roles[id], Methods: []string{"/*.*/*"}}.Build(), nil
}
func (d *Directory) Watch(_ *rstr.SyncWatchRequest, s grpc.ServerStreamingServer[rstr.SyncEvent]) error {
	if err := s.SendHeader(metadata.Pairs("ready", "yes")); err != nil {
		return err
	}
	for {
		select {
		case <-s.Context().Done():
			return s.Context().Err()
		case id := <-d.events:
			if err := s.Send(rstr.SyncEvent_builder{Holder: id.Bytes(), Tenant: d.tenant.GetId(), Reason: rstr.SyncReason_SYNC_REASON_REACH}.Build()); err != nil {
				return err
			}
		}
	}
}

var missing = status.Error(codes.NotFound, "key not found")

func (d *Directory) Introspect(_ context.Context, req *pdpb.TokenIntrospectRequest) (*pdpb.TokenIntrospectResponse, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	v := d.keys[req.GetToken()]
	if v == nil {
		return nil, missing
	}
	v.SetDateUsed(timestamppb.Now())
	return pdpb.TokenIntrospectResponse_builder{Id: v.GetHolder().GetId(), TenantId: d.tenant.GetId(), CredentialId: v.GetId(), DateExpired: v.GetDateExpired(), Scope: v.GetScope(), SignIn: v.GetSignIn(), Grant: pdpb.Grant_builder{AnyTenant: true, AnySet: true, Actions: v.GetMethods()}.Build()}.Build(), nil
}
func (s *keys) List(_ context.Context, req *rstr.ApiKeyListRequest) (*rstr.ApiKeyListResponse, error) {
	s.d.mu.Lock()
	defer s.d.mu.Unlock()
	out := []*rstr.ApiKey{}
	if len(req.GetFilters()) != 1 {
		return nil, status.Error(codes.InvalidArgument, "expected an owner filter")
	}
	who := req.GetFilters()[0].GetHolder().GetId()
	for _, v := range s.d.keys {
		if bytes.Equal(who, v.GetHolder().GetId()) {
			out = append(out, proto.CloneOf(v))
		}
	}
	return rstr.ApiKeyListResponse_builder{Items: out}.Build(), nil
}
func (s *keys) Get(_ context.Context, req *rstr.ApiKeyGetRequest) (*rstr.ApiKey, error) {
	s.d.mu.Lock()
	defer s.d.mu.Unlock()
	for _, v := range s.d.keys {
		if bytes.Equal(req.GetRef().GetId(), v.GetId()) {
			return proto.CloneOf(v), nil
		}
	}
	return nil, missing
}
func (s *keys) Revoke(_ context.Context, req *rstr.ApiKeyRevokeRequest) (*rstr.ApiKeyRevokeResponse, error) {
	s.d.mu.Lock()
	defer s.d.mu.Unlock()
	for raw, v := range s.d.keys {
		if bytes.Equal(req.GetRef().GetId(), v.GetId()) {
			delete(s.d.keys, raw)
			return &rstr.ApiKeyRevokeResponse{}, nil
		}
	}
	return nil, missing
}
