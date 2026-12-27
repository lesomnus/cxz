// Package hubstore is what a multi-user hub remembers: who has signed in to
// it, the nodes they attached, the access tokens they made, and what of theirs
// the hub keeps for those nodes.
// It is the gateway's own file, apart from the Manager's databases, because
// the Manager has one owner and knows nothing of the people a hub in front of
// it serves.
//
// Tables are added as steps of [migrations], one after another and never
// edited, so a hub that is already running moves forward by the steps it lacks.
package hubstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/lesomnus/payday/config"
	_ "github.com/lesomnus/payday/config/dbsqlite3"
)

// Name is the store's file in the hub's state directory.
const Name = "hub.db"

// TokenIssuer and TokenSubject are who the shared access token signs in: one
// administrator the hub always has. No provider can name them, since an issuer
// is a URL a hub was configured with and this is not one.
const (
	TokenIssuer  = "cxz:token"
	TokenSubject = "admin"
)

// ErrNotFound is a user the store does not have.
var ErrNotFound = errors.New("hub store: no such user")

// migrations take the schema from generation i to i+1. A step that has been
// released is never changed; what comes next is another step.
var migrations = [][]string{
	{
		`CREATE TABLE users (
			id TEXT PRIMARY KEY,
			issuer TEXT NOT NULL,
			subject TEXT NOT NULL,
			email TEXT NOT NULL DEFAULT '',
			name TEXT NOT NULL DEFAULT '',
			is_admin BOOLEAN NOT NULL DEFAULT 0,
			date_created DATETIME NOT NULL,
			date_last_seen DATETIME NOT NULL,
			UNIQUE (issuer, subject)
		)`,
	},
	{
		// credential_hash is absent until the node has joined.
		`CREATE TABLE nodes (
			id TEXT PRIMARY KEY,
			owner TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			credential_hash TEXT UNIQUE,
			date_created DATETIME NOT NULL,
			date_joined DATETIME,
			date_last_attached DATETIME,
			UNIQUE (owner, name)
		)`,
		`CREATE TABLE join_tokens (
			hash TEXT PRIMARY KEY,
			node TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
			date_expires DATETIME NOT NULL,
			date_redeemed DATETIME
		)`,
		`CREATE INDEX join_tokens_node ON join_tokens(node)`,
	},
	{
		// One that is erased is kept, without its files, for as long as a node
		// may still hold it. Making it again revives the row, so a name is one
		// row and what each node was given stays known.
		`CREATE TABLE skills (
			id TEXT PRIMARY KEY,
			owner TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			description TEXT NOT NULL,
			digest TEXT NOT NULL,
			enabled BOOLEAN NOT NULL,
			revision INTEGER NOT NULL,
			date_created DATETIME NOT NULL,
			date_updated DATETIME NOT NULL,
			date_erased DATETIME,
			UNIQUE (owner, name)
		)`,
		`CREATE TABLE skill_files (
			skill TEXT NOT NULL REFERENCES skills(id) ON DELETE CASCADE,
			path TEXT NOT NULL,
			data BLOB NOT NULL,
			executable BOOLEAN NOT NULL,
			PRIMARY KEY (skill, path)
		)`,
		`CREATE TABLE node_skills (
			node TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
			skill TEXT NOT NULL REFERENCES skills(id) ON DELETE CASCADE,
			status TEXT NOT NULL,
			revision INTEGER NOT NULL,
			applied_digest TEXT NOT NULL,
			offered_digest TEXT NOT NULL,
			node_digest TEXT NOT NULL,
			last_error TEXT NOT NULL,
			version INTEGER NOT NULL,
			date_updated DATETIME NOT NULL,
			PRIMARY KEY (node, skill)
		)`,
		`CREATE INDEX node_skills_skill ON node_skills(skill)`,
	},
	{
		// Empty for people who last signed in before this was kept.
		`ALTER TABLE users ADD COLUMN email_verified TEXT NOT NULL DEFAULT ''`,
	},
	{
		`CREATE TABLE access_tokens (
			id TEXT PRIMARY KEY,
			owner TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			hash TEXT NOT NULL UNIQUE,
			date_created DATETIME NOT NULL,
			date_expires DATETIME NOT NULL,
			date_last_used DATETIME
		)`,
		`CREATE INDEX access_tokens_owner ON access_tokens(owner)`,
	},
	{
		// What describes an account, and no login of it. A removed one is kept:
		// nodes keep theirs, retired, and it may be restored.
		`CREATE TABLE accounts (
			id TEXT PRIMARY KEY,
			owner TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			profile_key TEXT NOT NULL,
			alias TEXT NOT NULL,
			name TEXT NOT NULL,
			description TEXT NOT NULL,
			agent TEXT NOT NULL,
			auth_backend TEXT NOT NULL,
			login_identity TEXT NOT NULL,
			revision INTEGER NOT NULL,
			date_created DATETIME NOT NULL,
			date_updated DATETIME NOT NULL,
			date_erased DATETIME,
			UNIQUE (owner, profile_key),
			UNIQUE (owner, alias)
		)`,
		// A state is an AccountState in JSON, empty when there is none.
		`CREATE TABLE node_accounts (
			node TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
			account TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
			excluded BOOLEAN NOT NULL DEFAULT 0,
			status TEXT NOT NULL,
			revision INTEGER NOT NULL,
			applied_state TEXT NOT NULL,
			offered_state TEXT NOT NULL,
			node_state TEXT NOT NULL,
			last_error TEXT NOT NULL,
			version INTEGER NOT NULL,
			date_updated DATETIME NOT NULL,
			PRIMARY KEY (node, account)
		)`,
		`CREATE INDEX node_accounts_account ON node_accounts(account)`,
	},
	{
		// What a node last said of its version and how it updates, in JSON.
		`CREATE TABLE node_versions (
			node TEXT PRIMARY KEY REFERENCES nodes(id) ON DELETE CASCADE,
			status TEXT NOT NULL,
			date_seen DATETIME NOT NULL
		)`,
		// Who asked and who cancelled are kept as they were, and not tied to the
		// users there are. A node has one at most that is not finished.
		`CREATE TABLE node_updates (
			id TEXT PRIMARY KEY,
			node TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
			batch TEXT NOT NULL DEFAULT '',
			position INTEGER NOT NULL DEFAULT 0,
			requester TEXT NOT NULL,
			installation TEXT NOT NULL,
			target TEXT NOT NULL,
			state TEXT NOT NULL,
			from_version TEXT NOT NULL DEFAULT '',
			to_version TEXT NOT NULL DEFAULT '',
			turns INTEGER NOT NULL DEFAULT 0,
			code TEXT NOT NULL DEFAULT '',
			reason TEXT NOT NULL DEFAULT '',
			cancelled_by TEXT NOT NULL DEFAULT '',
			date_created DATETIME NOT NULL,
			date_expires DATETIME NOT NULL,
			date_updated DATETIME NOT NULL,
			date_delivered DATETIME,
			date_finished DATETIME
		)`,
		`CREATE UNIQUE INDEX node_updates_open ON node_updates(node) WHERE date_finished IS NULL`,
		`CREATE INDEX node_updates_node ON node_updates(node, date_created)`,
		`CREATE INDEX node_updates_batch ON node_updates(batch)`,
	},
}

// Verification is what a provider said of whether an email address is the
// person's. "" is that it is not known what it said, or that there was none to
// ask.
type Verification string

const (
	EmailVerified   Verification = "yes"
	EmailUnverified Verification = "no"
	// EmailUnstated is a provider that said nothing of it.
	EmailUnstated Verification = "unstated"
)

// User is somebody who has signed in. ID is the hub's own and does not change
// while the store lives; Issuer and Subject are how the provider names them.
// Email, Name and EmailVerified are what the provider last said, be it at a
// sign-in that was refused, and identify nobody.
type User struct {
	ID              uuid.UUID
	Issuer, Subject string
	Email, Name     string
	EmailVerified   Verification
	Admin           bool
	Created         time.Time
	LastSeen        time.Time
}

// SignIn is what a sign-in establishes about a user.
type SignIn struct {
	Issuer, Subject string
	Email, Name     string
	EmailVerified   Verification
	Admin           bool
}

type Store struct{ db *sql.DB }

// Prepare makes the state directory and an empty private store in it, so both
// belong to whoever runs this rather than to a container that writes there
// later. It leaves what already exists alone.
func Prepare(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, Name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return f.Close()
}

// Open opens the store in dir, creating it when there is none.
func Open(ctx context.Context, dir string) (*Store, error) {
	if err := Prepare(dir); err != nil {
		return nil, fmt.Errorf("hub store: %w", err)
	}
	path := filepath.Join(dir, Name)
	query := "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: (&url.URL{Scheme: "file", Path: path}).String() + query, MaxOpenConns: 1}).Open(ctx)
	if err != nil {
		return nil, fmt.Errorf("hub store: %w", err)
	}
	s := &Store{db: db}
	if err = s.migrate(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("hub store: %w", err)
	}
	// SQLite makes its files beside the store with the umask's mode. They hold
	// the same rows, and live as long as the one connection does.
	for _, suffix := range []string{"-wal", "-shm"} {
		if err = os.Chmod(path+suffix, 0600); err != nil && !errors.Is(err, fs.ErrNotExist) {
			db.Close()
			return nil, fmt.Errorf("hub store: %w", err)
		}
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
		return err
	}
	var generation int
	err = tx.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM meta WHERE key='schema'`).Scan(&generation)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if generation > len(migrations) {
		return fmt.Errorf("written by a newer cxz (schema %d, this build understands %d)", generation, len(migrations))
	}
	for _, step := range migrations[generation:] {
		for _, q := range step {
			if _, err = tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO meta VALUES ('schema', ?)`, fmt.Sprint(len(migrations))); err != nil {
		return err
	}
	return tx.Commit()
}

const userColumns = `id, issuer, subject, email, name, is_admin, date_created, date_last_seen, email_verified`

// SignIn records a sign-in and answers the user it is. Somebody new is given an
// ID; somebody known keeps theirs and takes what this sign-in said of them.
func (s *Store) SignIn(ctx context.Context, v SignIn) (User, error) {
	if v.Issuer == "" || v.Subject == "" {
		return User{}, fmt.Errorf("hub store: a user needs an issuer and a subject")
	}
	id, err := uuid.NewV7()
	if err != nil {
		return User{}, err
	}
	now := time.Now().UTC()
	return scan(s.db.QueryRowContext(ctx, `INSERT INTO users (`+userColumns+`) VALUES (?,?,?,?,?,?,?,?,?)
		ON CONFLICT (issuer, subject) DO UPDATE SET
			email=excluded.email, name=excluded.name, is_admin=excluded.is_admin, date_last_seen=excluded.date_last_seen, email_verified=excluded.email_verified
		RETURNING `+userColumns, id.String(), v.Issuer, v.Subject, v.Email, v.Name, v.Admin, now, now, v.EmailVerified))
}

// Refused keeps what a provider says of somebody by now whose sign-in was
// refused for it. Somebody the store does not know stays unknown.
func (s *Store) Refused(ctx context.Context, v SignIn) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET email=?, name=?, email_verified=? WHERE issuer=? AND subject=?`,
		v.Email, v.Name, v.EmailVerified, v.Issuer, v.Subject)
	return err
}

// User answers one user, or [ErrNotFound].
func (s *Store) User(ctx context.Context, id uuid.UUID) (User, error) {
	u, err := scan(s.db.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id=?`, id.String()))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// Users answers everybody who has signed in, the earliest first.
func (s *Store) Users(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+userColumns+` FROM users ORDER BY date_created, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func scan(row interface{ Scan(...any) error }) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Issuer, &u.Subject, &u.Email, &u.Name, &u.Admin, &u.Created, &u.LastSeen, &u.EmailVerified)
	return u, err
}
