package lifecycle

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"

	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func runtimeAccountRef(key string) *resource.AccountRef {
	return resource.AccountRef_builder{Id: resourceID(9, key)}.Build()
}

// The caller holds shared.mu. Reusing a renamed account's old public alias
// allocates a different profile and UUID instead of sharing its authentication.
func (s Layer) newAccountProfile(ctx context.Context, alias string) (string, error) {
	var exists bool
	if err := s.shared.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM account WHERE id=?)`, projectid.String(resourceID(9, alias))).Scan(&exists); err != nil {
		return "", err
	}
	if !exists {
		return alias, nil
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return "account-" + hex.EncodeToString(random[:]), nil
}

// keyedAccount answers the account registered here under a key its caller
// chose, and nothing when the key is free. The caller holds shared.mu.
//
// The key is what the account is, so the one that has it is the one that was
// asked for, whatever it is called or says about itself here. An account of
// another agent is not, nor one of another backend where that never changes:
// nothing would make the two the same.
func (s Layer) keyedAccount(ctx context.Context, key, agent, backend string) (*resource.Account, error) {
	a, err := s.Next().Account().Get(ctx, resource.AccountGetRequest_builder{Ref: runtimeAccountRef(key), Select: resource.AccountSelect_builder{All: ptr(true)}.Build()}.Build())
	if status.Code(err) == codes.NotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !accounts.SameAccount(a.GetAgent(), a.GetAuthBackend(), agent, backend) {
		return nil, status.Errorf(codes.FailedPrecondition, "account profile key %s belongs to account %s here, which is for %s with %s", key, a.GetAlias(), a.GetAgent(), a.GetAuthBackend())
	}
	return a, nil
}

// inUse refuses a retired account where one is chosen for something new. What
// an account already has is not asked about: its sessions start, resume and are
// read as before.
func inUse(a *resource.Account) error {
	if a.GetRetired() {
		return status.Errorf(codes.FailedPrecondition, "account %s is retired; restore it or choose another account", a.GetAlias())
	}
	return nil
}

func (s Layer) accountAlias(ctx context.Context, key string) (string, error) {
	a, err := s.Next().Account().Get(ctx, resource.AccountGetRequest_builder{Ref: runtimeAccountRef(key), Select: resource.AccountSelect_builder{Alias: ptr(true)}.Build()}.Build())
	if err != nil {
		return "", fmt.Errorf("resolve account profile: %w", err)
	}
	return a.GetAlias(), nil
}
