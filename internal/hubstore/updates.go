package hubstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

var (
	// ErrUpdateOpen is a node that has a request which is not finished.
	ErrUpdateOpen = errors.New("hub store: an update of this node was asked for already")
	// ErrNoUpdate is a request that is not there, or is finished.
	ErrNoUpdate = errors.New("hub store: no such update")
)

// updatesKept is how many finished requests of a node are kept.
const updatesKept = 20

// NodeUpdate is one request that a node update itself. The zero time is never.
type NodeUpdate struct {
	ID, Node uuid.UUID
	// Batch is the sequence it is a part of, at Position; nil for one alone.
	Batch    uuid.UUID
	Position int
	// Requester is the user who asked.
	Requester uuid.UUID
	// Installation is the one the node was when it was asked for, empty when
	// that was not known.
	Installation string
	Target       string
	State        string
	From, To     string
	Turns        int
	Code, Reason string
	// CancelledBy is the user who asked for it to be taken back.
	CancelledBy uuid.UUID

	Created, Expires, Updated time.Time
	// Delivered is when it was first sent, so that the node may have it.
	Delivered, Finished time.Time
}

// NodeVersion is what a node last said of itself, in the words of the package
// that asks.
type NodeVersion struct {
	Node   uuid.UUID
	Status []byte
	Seen   time.Time
}

func (s *Store) PutNodeVersion(ctx context.Context, v NodeVersion) error {
	return affected(s.db.ExecContext(ctx, `INSERT INTO node_versions (node, status, date_seen) SELECT id, ?, ? FROM nodes WHERE id=?
		ON CONFLICT (node) DO UPDATE SET status=excluded.status, date_seen=excluded.date_seen`,
		string(v.Status), v.Seen.UTC(), v.Node.String()))(ErrNoNode)
}

func (s *Store) NodeVersions(ctx context.Context) (map[uuid.UUID]NodeVersion, error) {
	all, err := collect(ctx, s.db, func(row scanner) (NodeVersion, error) {
		var v NodeVersion
		var status string
		err := row.Scan(&v.Node, &status, &v.Seen)
		v.Status = []byte(status)
		return v, err
	}, `SELECT node, status, date_seen FROM node_versions`)
	out := make(map[uuid.UUID]NodeVersion, len(all))
	for _, v := range all {
		out[v.Node] = v
	}
	return out, err
}

const updateColumns = `id, node, batch, position, requester, installation, target, state, from_version, to_version, turns, code, reason, cancelled_by,
	date_created, date_expires, date_updated, date_delivered, date_finished`

func optional(id uuid.UUID) string {
	if id == uuid.Nil {
		return ""
	}
	return id.String()
}

func scanUpdate(row scanner) (NodeUpdate, error) {
	var v NodeUpdate
	var batch, cancelled string
	var delivered, finished sql.NullTime
	err := row.Scan(&v.ID, &v.Node, &batch, &v.Position, &v.Requester, &v.Installation, &v.Target, &v.State, &v.From, &v.To, &v.Turns, &v.Code, &v.Reason, &cancelled,
		&v.Created, &v.Expires, &v.Updated, &delivered, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return v, ErrNoUpdate
	}
	if err != nil {
		return v, fmt.Errorf("hub store: update: %w", err)
	}
	v.Delivered, v.Finished = delivered.Time, finished.Time
	if batch != "" {
		v.Batch, err = uuid.Parse(batch)
	}
	if err == nil && cancelled != "" {
		v.CancelledBy, err = uuid.Parse(cancelled)
	}
	return v, err
}

func orNull(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC()
}

// AddUpdates adds requests, all of them or none: [ErrUpdateOpen] is that one of
// the nodes has one already.
func (s *Store) AddUpdates(ctx context.Context, all ...NodeUpdate) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, v := range all {
		var open int
		if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM node_updates WHERE node=? AND date_finished IS NULL`, v.Node.String()).Scan(&open); err != nil {
			return err
		}
		if open > 0 {
			return ErrUpdateOpen
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM node_updates WHERE node=? AND id NOT IN (SELECT id FROM node_updates WHERE node=? ORDER BY date_created DESC, id DESC LIMIT ?)`,
			v.Node.String(), v.Node.String(), updatesKept); err != nil {
			return err
		}
		if err = affected(tx.ExecContext(ctx, `INSERT INTO node_updates (id, node, batch, position, requester, installation, target, state, from_version, date_created, date_expires, date_updated)
			SELECT ?, id, ?, ?, ?, ?, ?, ?, ?, ?, ?, ? FROM nodes WHERE id=?`,
			v.ID.String(), optional(v.Batch), v.Position, v.Requester.String(), v.Installation, v.Target, v.State, v.From,
			v.Created.UTC(), v.Expires.UTC(), v.Created.UTC(), v.Node.String()))(ErrNoNode); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ChangeUpdate writes what change makes of a request that is not finished, and
// answers it. An error of change's leaves it as it was.
func (s *Store) ChangeUpdate(ctx context.Context, id uuid.UUID, change func(*NodeUpdate) error) (NodeUpdate, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return NodeUpdate{}, err
	}
	defer tx.Rollback()
	v, err := scanUpdate(tx.QueryRowContext(ctx, `SELECT `+updateColumns+` FROM node_updates WHERE id=? AND date_finished IS NULL`, id.String()))
	if err != nil {
		return v, err
	}
	before := v
	if err = change(&v); err != nil {
		return before, err
	}
	if v == before {
		return v, nil
	}
	v.Updated = time.Now().UTC()
	if _, err = tx.ExecContext(ctx, `UPDATE node_updates SET state=?, from_version=?, to_version=?, turns=?, code=?, reason=?, cancelled_by=?, date_updated=?, date_delivered=?, date_finished=? WHERE id=?`,
		v.State, v.From, v.To, v.Turns, v.Code, v.Reason, optional(v.CancelledBy), v.Updated, orNull(v.Delivered), orNull(v.Finished), id.String()); err != nil {
		return before, err
	}
	return v, tx.Commit()
}

// Update answers one request, finished or not.
func (s *Store) Update(ctx context.Context, id uuid.UUID) (NodeUpdate, error) {
	return scanUpdate(s.db.QueryRowContext(ctx, `SELECT `+updateColumns+` FROM node_updates WHERE id=?`, id.String()))
}

// OpenUpdate answers the node's request that is not finished, or [ErrNoUpdate].
func (s *Store) OpenUpdate(ctx context.Context, node uuid.UUID) (NodeUpdate, error) {
	return scanUpdate(s.db.QueryRowContext(ctx, `SELECT `+updateColumns+` FROM node_updates WHERE node=? AND date_finished IS NULL`, node.String()))
}

// OpenUpdates answers every request that is not finished, in the order they are
// to be done.
func (s *Store) OpenUpdates(ctx context.Context) ([]NodeUpdate, error) {
	return collect(ctx, s.db, scanUpdate, `SELECT `+updateColumns+` FROM node_updates WHERE date_finished IS NULL ORDER BY date_created, position, id`)
}

// LastUpdates answers each node's last request.
func (s *Store) LastUpdates(ctx context.Context) (map[uuid.UUID]NodeUpdate, error) {
	all, err := collect(ctx, s.db, scanUpdate, `SELECT `+updateColumns+` FROM node_updates ORDER BY date_finished IS NULL, date_created, id`)
	out := map[uuid.UUID]NodeUpdate{}
	for _, v := range all {
		out[v.Node] = v
	}
	return out, err
}
