package hubstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/lesomnus/cxz/internal/attach"
)

// AccessTokenPrefix is [attach.AccessTokenPrefix].
const AccessTokenPrefix = attach.AccessTokenPrefix

// usedEvery is how exactly it is known when a token was last used. A client
// calls many times a second, and each time would be a write.
const usedEvery = time.Minute

var (
	// ErrNoAccessToken is a personal access token the store does not have.
	ErrNoAccessToken = errors.New("hub store: no such access token")
	// ErrAccessTokenExpired is one it has, whose time is over.
	ErrAccessTokenExpired = errors.New("hub store: access token expired")
	// ErrTooManyAccessTokens is somebody who has as many as they may.
	ErrTooManyAccessTokens = errors.New("hub store: too many access tokens")
)

// AccessToken is what is kept of a personal access token: whose it is, what they
// call it and how long it is good for. The token itself is told once, when it is
// made. LastUsed is the zero time until it is used.
type AccessToken struct {
	ID, Owner                  uuid.UUID
	Name                       string
	Created, Expires, LastUsed time.Time
}

const accessTokenColumns = `id, owner, name, date_created, date_expires, date_last_used`

// CreateAccessToken makes a token of a user who has fewer than most, and answers
// it. Expired ones count until they are deleted.
func (s *Store) CreateAccessToken(ctx context.Context, owner uuid.UUID, name string, lifetime time.Duration, most int) (AccessToken, string, error) {
	var none AccessToken
	id, err := uuid.NewV7()
	if err != nil {
		return none, "", err
	}
	value, _ := secret()
	value = AccessTokenPrefix + value
	now := time.Now().UTC()
	// Counted by the same statement that inserts, so that two at once cannot
	// both be the last.
	v, err := scanAccessToken(s.db.QueryRowContext(ctx, `INSERT INTO access_tokens (id, owner, name, hash, date_created, date_expires)
		SELECT ?,?,?,?,?,? WHERE (SELECT COUNT(*) FROM access_tokens WHERE owner=?) < ? RETURNING `+accessTokenColumns,
		id.String(), owner.String(), name, digest(value), now, now.Add(lifetime), owner.String(), most))
	if errors.Is(err, sql.ErrNoRows) {
		return none, "", ErrTooManyAccessTokens
	}
	if err != nil {
		return none, "", err
	}
	return v, value, nil
}

// AccessTokens answers a user's tokens, the earliest first, expired ones too.
func (s *Store) AccessTokens(ctx context.Context, owner uuid.UUID) ([]AccessToken, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+accessTokenColumns+` FROM access_tokens WHERE owner=? ORDER BY date_created, id`, owner.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AccessToken
	for rows.Next() {
		v, err := scanAccessToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// DeleteAccessToken revokes a user's token. [ErrNoAccessToken] is one that is
// not theirs, too.
func (s *Store) DeleteAccessToken(ctx context.Context, owner, id uuid.UUID) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM access_tokens WHERE id=? AND owner=?`, id.String(), owner.String()))(ErrNoAccessToken)
}

// UseAccessToken answers whose a token is and records that it was used. One that
// expired is [ErrAccessTokenExpired]; anything else is [ErrNoAccessToken].
func (s *Store) UseAccessToken(ctx context.Context, value string) (AccessToken, User, error) {
	var user User
	v, err := scanAccessToken(s.db.QueryRowContext(ctx, `SELECT `+accessTokenColumns+` FROM access_tokens WHERE hash=?`, digest(value)))
	if errors.Is(err, sql.ErrNoRows) {
		return v, user, ErrNoAccessToken
	}
	if err != nil {
		return v, user, err
	}
	now := time.Now().UTC()
	if !now.Before(v.Expires) {
		return v, user, ErrAccessTokenExpired
	}
	if user, err = s.User(ctx, v.Owner); err != nil {
		return v, user, err
	}
	if now.Sub(v.LastUsed) >= usedEvery {
		v.LastUsed = now
		_, err = s.db.ExecContext(ctx, `UPDATE access_tokens SET date_last_used=? WHERE id=?`, now, v.ID.String())
	}
	return v, user, err
}

func scanAccessToken(row interface{ Scan(...any) error }) (AccessToken, error) {
	var v AccessToken
	var used sql.NullTime
	err := row.Scan(&v.ID, &v.Owner, &v.Name, &v.Created, &v.Expires, &used)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		err = fmt.Errorf("hub store: access token: %w", err)
	}
	v.LastUsed = used.Time
	return v, err
}
