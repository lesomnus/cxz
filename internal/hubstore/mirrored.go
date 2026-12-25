package hubstore

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// The statuses of something the hub brings to a node. Without one nothing has
// been tried.
const (
	// StatusPending is one that is to be brought to the node.
	StatusPending = "pending"
	// StatusSynced is one that was there as the hub has it, at the revision that
	// is recorded with it.
	StatusSynced = "synced"
	// StatusConflict is one that stands against something at the node the hub
	// never gave it.
	StatusConflict = "conflict"
	// StatusKept is a conflict its owner decided for the node: the hub leaves it
	// alone there.
	StatusKept = "kept"
	// StatusFailed is one the node refused.
	StatusFailed = "failed"
)

var (
	// ErrNoConflict is a decision about a node that has nothing to decide.
	ErrNoConflict = errors.New("hub store: nothing to decide")
	// ErrStale is a record of a node that something else changed first: what it is
	// a record of, or a decision of its owner's about it.
	ErrStale = errors.New("hub store: changed meanwhile")
)

// mirrored names the tables of one kind of thing that is brought to nodes, which
// are written the same way for each: the things with their owner and revision,
// and what is known of each of them at each node.
type mirrored struct{ items, item, records, applied, offered, held string }

var mirroredSkills = mirrored{"skills", "skill", "node_skills", "applied_digest", "offered_digest", "node_digest"}

func (m mirrored) sql(query string) string {
	return strings.NewReplacer("{items}", m.items, "{item}", m.item, "{records}", m.records, "{applied}", m.applied, "{offered}", m.offered, "{held}", m.held).Replace(query)
}

// querier is a store or a transaction of it.
type querier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// nodeRecord is what is written of one thing at one node. What was applied,
// offered and held is whatever the kind tells its versions apart by.
type nodeRecord struct {
	node, item             uuid.UUID
	status                 string
	revision               int64
	applied, offered, held any
	err                    string
	version                int64
}

// record replaces what is known of a thing at a node and answers columns of the
// new record. There is no row when the record is not the one it was read as, or
// when the thing is not at that revision any more.
func (m mirrored) record(ctx context.Context, db querier, v nodeRecord, columns string) *sql.Row {
	return db.QueryRowContext(ctx, m.sql(`INSERT INTO {records} (node, {item}, status, revision, {applied}, {offered}, {held}, last_error, version, date_updated)
		SELECT nodes.id, {items}.id, ?, ?, ?, ?, ?, ?, 1, ? FROM nodes JOIN {items} ON {items}.owner=nodes.owner
			WHERE nodes.id=? AND {items}.id=? AND {items}.revision=?
			AND ?=COALESCE((SELECT version FROM {records} WHERE node=nodes.id AND {item}={items}.id), 0)
		ON CONFLICT (node, {item}) DO UPDATE SET status=excluded.status, revision=excluded.revision, {applied}=excluded.{applied},
			{offered}=excluded.{offered}, {held}=excluded.{held}, last_error=excluded.last_error,
			version=version+1, date_updated=excluded.date_updated
		RETURNING `)+columns,
		v.status, v.revision, v.applied, v.offered, v.held, v.err, time.Now().UTC(), v.node.String(), v.item.String(), v.revision, v.version)
}

// decide is an owner's answer to a conflict: the node's own version stays and the
// hub leaves it alone, or what the node was found with may be replaced. The
// latter also takes back the former. What the node holds by then may be something
// else again, which is another conflict.
func (m mirrored) decide(ctx context.Context, db querier, node, item uuid.UUID, keep bool) error {
	set, status := `status=?`, StatusKept
	if !keep {
		set, status = `status=?, {applied}={held}`, StatusPending
	}
	return affected(db.ExecContext(ctx, m.sql(`UPDATE {records} SET `+set+`, last_error='', version=version+1, date_updated=? WHERE node=? AND {item}=? AND status IN (?,?)`),
		status, time.Now().UTC(), node.String(), item.String(), StatusConflict, StatusKept))(ErrNoConflict)
}

type scanner interface{ Scan(...any) error }

func collect[T any](ctx context.Context, db querier, scan func(scanner) (T, error), query string, args ...any) ([]T, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
