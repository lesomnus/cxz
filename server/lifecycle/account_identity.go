package lifecycle

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Public aliases can change; authentication paths, grants, binding IDs and
// running agents keep their original profile key. This mapping contains no
// credentials and is retained across metadata edits and Manager restarts.
//
// It is what decides. Account.profile_key is the same value where clients read
// it, written with it and filled in here for rows that have none: those of
// before the column, and those an older Manager registered in between, which
// knows this table and not the column.
func accountIdentitySchema(ctx context.Context, db *sql.DB) error {
	for _, query := range []string{
		`CREATE TABLE IF NOT EXISTS account_runtime_identity (account_id TEXT PRIMARY KEY REFERENCES account(id) ON DELETE CASCADE, profile_key TEXT NOT NULL UNIQUE)`,
		`INSERT OR IGNORE INTO account_runtime_identity(account_id,profile_key) SELECT id,alias FROM account`,
		`UPDATE account SET profile_key=(SELECT profile_key FROM account_runtime_identity WHERE account_id=account.id) WHERE profile_key IS NULL OR profile_key=''`,
	} {
		if _, err := db.ExecContext(ctx, query); err != nil {
			return err
		}
	}
	return nil
}

func runtimeAccountRef(key string) *resource.AccountRef {
	return resource.AccountRef_builder{Id: resourceID(9, key)}.Build()
}

func (s Layer) accountProfile(ctx context.Context, a *resource.Account) (string, error) {
	id := projectid.String(a.GetId())
	var key string
	err := s.shared.db.QueryRowContext(ctx, `SELECT profile_key FROM account_runtime_identity WHERE account_id=?`, id).Scan(&key)
	if !errors.Is(err, sql.ErrNoRows) {
		return key, err
	}
	if _, err := s.shared.db.ExecContext(ctx, `INSERT OR IGNORE INTO account_runtime_identity(account_id,profile_key) VALUES(?,?)`, id, a.GetAlias()); err != nil {
		return "", err
	}
	err = s.shared.db.QueryRowContext(ctx, `SELECT profile_key FROM account_runtime_identity WHERE account_id=?`, id).Scan(&key)
	return key, err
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
