package hubstore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// JoinTokenLifetime is how long somebody has to carry a join token to the
// machine it is for.
const JoinTokenLifetime = 15 * time.Minute

var (
	// ErrNoNode is a node the store does not have.
	ErrNoNode = errors.New("hub store: no such node")
	// ErrJoinRefused is a join token that is not one, or not any more. Which of
	// those it is, is not said.
	ErrJoinRefused = errors.New("hub store: join token refused")
)

// Node is a gateway somebody attached to the hub. ID is its address; Name is
// its owner's word for it, and unique among theirs only.
type Node struct {
	ID    uuid.UUID
	Owner uuid.UUID
	Name  string
	// Created, and when it last redeemed a join token and last attached; the
	// zero time is never.
	Created, Joined, LastAttached time.Time
}

// secret is a credential and what is kept of it. It is 32 random bytes, so
// there is nothing to guess from its hash, and a plain SHA-256 is the right one:
// a slow or salted hash protects what a person chose. Finding the row by the
// hash also compares nothing whose timing would tell of the secret.
func secret() (value, hash string) {
	var raw [32]byte
	_, _ = rand.Read(raw[:]) // never fails; see crypto/rand
	value = hex.EncodeToString(raw[:])
	return value, digest(value)
}

func digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

const nodeColumns = `id, owner, name, date_created, date_joined, date_last_attached`

// CreateNode adds a node that has yet to join, and the token it joins with.
func (s *Store) CreateNode(ctx context.Context, owner uuid.UUID, name string) (Node, string, time.Time, error) {
	var node Node
	id, err := uuid.NewV7()
	if err != nil {
		return node, "", time.Time{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return node, "", time.Time{}, err
	}
	defer tx.Rollback()
	node, err = scanNode(tx.QueryRowContext(ctx, `INSERT INTO nodes (id, owner, name, date_created) VALUES (?,?,?,?) RETURNING `+nodeColumns,
		id.String(), owner.String(), name, time.Now().UTC()))
	if err != nil {
		return node, "", time.Time{}, err
	}
	token, expires, err := issue(ctx, tx, id)
	if err != nil {
		return node, "", time.Time{}, err
	}
	return node, token, expires, tx.Commit()
}

// IssueJoinToken makes a node's only join token: what it had before, redeemed
// or not, is gone. The node's credential stays until the token is redeemed.
func (s *Store) IssueJoinToken(ctx context.Context, node uuid.UUID) (string, time.Time, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", time.Time{}, err
	}
	defer tx.Rollback()
	var exists int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM nodes WHERE id=?`, node.String()).Scan(&exists); err != nil {
		return "", time.Time{}, err
	}
	if exists == 0 {
		return "", time.Time{}, ErrNoNode
	}
	token, expires, err := issue(ctx, tx, node)
	if err != nil {
		return "", time.Time{}, err
	}
	return token, expires, tx.Commit()
}

func issue(ctx context.Context, tx *sql.Tx, node uuid.UUID) (string, time.Time, error) {
	if _, err := tx.ExecContext(ctx, `DELETE FROM join_tokens WHERE node=?`, node.String()); err != nil {
		return "", time.Time{}, err
	}
	token, hash := secret()
	expires := time.Now().UTC().Add(JoinTokenLifetime)
	_, err := tx.ExecContext(ctx, `INSERT INTO join_tokens (hash, node, date_expires) VALUES (?,?,?)`, hash, node.String(), expires)
	return token, expires, err
}

// NodeByJoinToken answers which node a join token is for that could be redeemed
// now, or [ErrJoinRefused]. It leaves the token as it is.
func (s *Store) NodeByJoinToken(ctx context.Context, token string) (Node, error) {
	n, err := scanNode(s.db.QueryRowContext(ctx, `SELECT `+nodeColumns+` FROM nodes WHERE id=(SELECT node FROM join_tokens WHERE hash=? AND date_redeemed IS NULL AND date_expires>?)`,
		digest(token), time.Now().UTC()))
	if errors.Is(err, sql.ErrNoRows) {
		return Node{}, ErrJoinRefused
	}
	return n, err
}

// Redeem exchanges a join token for the node's credential, once. The node's
// previous credential, if it had one, is no longer one.
func (s *Store) Redeem(ctx context.Context, token string) (Node, string, error) {
	var none Node
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return none, "", err
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	var id string
	err = tx.QueryRowContext(ctx, `UPDATE join_tokens SET date_redeemed=? WHERE hash=? AND date_redeemed IS NULL AND date_expires>? RETURNING node`,
		now, digest(token), now).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return none, "", ErrJoinRefused
	}
	if err != nil {
		return none, "", err
	}
	credential, hash := secret()
	node, err := scanNode(tx.QueryRowContext(ctx, `UPDATE nodes SET credential_hash=?, date_joined=? WHERE id=? RETURNING `+nodeColumns, hash, now, id))
	if err != nil {
		return none, "", err
	}
	return node, credential, tx.Commit()
}

// NodeByCredential answers whose attach credential this is, or [ErrNoNode].
func (s *Store) NodeByCredential(ctx context.Context, credential string) (Node, error) {
	return found(scanNode(s.db.QueryRowContext(ctx, `SELECT `+nodeColumns+` FROM nodes WHERE credential_hash=?`, digest(credential))))
}

// Attached records that a node attached with a credential, which has to be the
// one it has now: [ErrNoNode] is a node that was removed or joined again since
// the credential was presented.
func (s *Store) Attached(ctx context.Context, node uuid.UUID, credential string) error {
	_, err := found(scanNode(s.db.QueryRowContext(ctx, `UPDATE nodes SET date_last_attached=? WHERE id=? AND credential_hash=? RETURNING `+nodeColumns,
		time.Now().UTC(), node.String(), digest(credential))))
	return err
}

// RenameNode calls a node something else. Nothing but the name is touched: the
// node keeps its address, its credential and what is known of it.
func (s *Store) RenameNode(ctx context.Context, node uuid.UUID, name string) (Node, error) {
	return found(scanNode(s.db.QueryRowContext(ctx, `UPDATE nodes SET name=? WHERE id=? RETURNING `+nodeColumns, name, node.String())))
}

// Nodes answers every node, the earliest first.
func (s *Store) Nodes(ctx context.Context) ([]Node, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+nodeColumns+` FROM nodes ORDER BY date_created, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Node
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// DeleteNode removes a node with its credential, its token and what is known of
// the skills it holds.
func (s *Store) DeleteNode(ctx context.Context, node uuid.UUID) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = affected(tx.ExecContext(ctx, `DELETE FROM nodes WHERE id=?`, node.String()))(ErrNoNode); err != nil {
		return err
	}
	if err = pruneSkills(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// affected turns a write that changed no row into the error that means.
func affected(res sql.Result, err error) func(none error) error {
	return func(none error) error {
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return errors.Join(err, none)
		}
		return nil
	}
}

func found(n Node, err error) (Node, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return Node{}, ErrNoNode
	}
	return n, err
}

func scanNode(row interface{ Scan(...any) error }) (Node, error) {
	var n Node
	var joined, attached sql.NullTime
	err := row.Scan(&n.ID, &n.Owner, &n.Name, &n.Created, &joined, &attached)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		err = fmt.Errorf("hub store: node: %w", err)
	}
	n.Joined, n.LastAttached = joined.Time, attached.Time
	return n, err
}
