package hubstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/lesomnus/cxz/internal/skillconfig"
)

const (
	// MaxSkills is how many skills a user may keep. A node takes no more than
	// this altogether, so what is past it could be on no node.
	MaxSkills = skillconfig.MaxSkills
	// MaxSkillBytes and MaxSkillFiles bound all the skills of a user, to what a
	// project takes. Everybody on a hub shares its disk.
	MaxSkillBytes = skillconfig.MaxProjectBytes
	MaxSkillFiles = skillconfig.MaxProjectFiles
)

var (
	// ErrNoSkill is a skill its owner does not have, or not any more.
	ErrNoSkill = errors.New("hub store: no such skill")
	// ErrSkillLimit is a skill there is no room for. What is returned says which
	// limit that is, for whoever keeps the skill.
	ErrSkillLimit = errors.New("hub store: too many skills")
)

type skillLimit string

func (e skillLimit) Error() string        { return string(e) }
func (e skillLimit) Is(target error) bool { return target == ErrSkillLimit }

// Skill is a skill somebody keeps at the hub. Its name is what identifies it to
// them and to their nodes. Revision moves with every change to it.
type Skill struct {
	ID, Owner                 uuid.UUID
	Name, Description, Digest string
	Enabled                   bool
	Revision                  int64
	Created, Updated          time.Time
	// Erased is when it was removed, and zero while it is there. A removed skill
	// is remembered until no node is known to hold it.
	Erased time.Time
}

// The statuses a node's skill is recorded with.
const (
	SkillPending  = StatusPending
	SkillSynced   = StatusSynced
	SkillConflict = StatusConflict
	SkillKept     = StatusKept
	SkillFailed   = StatusFailed
)

// NodeSkill is what the hub knows of one skill at one node.
type NodeSkill struct {
	Node, Skill uuid.UUID
	Status      string
	// Revision is the revision of the skill this speaks of.
	Revision int64
	// Applied is the digest the node last held from the hub, and Offered the one
	// it was last sent. They differ when the answer was lost, and then what the
	// node holds is either of them. Contents that are neither are its owner's own.
	Applied, Offered string
	// Held is the digest the node had when it was found in conflict.
	Held    string
	Error   string
	Updated time.Time
	// version is what the record was read at, so that two writers do not undo
	// each other; zero is a record that is yet to be made.
	version int64
}

const (
	skillColumns     = `id, owner, name, description, digest, enabled, revision, date_created, date_updated, date_erased`
	nodeSkillColumns = `node, skill, status, revision, applied_digest, offered_digest, node_digest, last_error, version, date_updated`
)

// PutSkill keeps a skill whole, replacing the one of that name. enabled is left
// as it was when nil, and off for a new one. It reports whether the skill is new.
// What it is given has to have passed [skillconfig.Check].
func (s *Store) PutSkill(ctx context.Context, owner uuid.UUID, name, description string, files []skillconfig.File, enabled *bool) (Skill, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Skill{}, false, err
	}
	defer tx.Rollback()
	prev, err := scanSkill(tx.QueryRowContext(ctx, `SELECT `+skillColumns+` FROM skills WHERE owner=? AND name=?`, owner.String(), name))
	known := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Skill{}, false, err
	}
	created := !known || !prev.Erased.IsZero()
	next := prev
	next.Description, next.Digest = description, skillconfig.Digest(files)
	if created {
		next.Enabled = false
	}
	if enabled != nil {
		next.Enabled = *enabled
	}
	if !created && next == prev {
		return prev, false, nil
	}

	var count, held, kept int64
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM skills WHERE owner=? AND name<>? AND date_erased IS NULL`, owner.String(), name).Scan(&count); err != nil {
		return Skill{}, false, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(LENGTH(data)),0), COUNT(*) FROM skill_files JOIN skills ON id=skill WHERE owner=? AND name<>?`, owner.String(), name).Scan(&held, &kept); err != nil {
		return Skill{}, false, err
	}
	for _, f := range files {
		held += int64(len(f.Data))
	}
	kept += int64(len(files))
	switch {
	case count >= MaxSkills:
		return Skill{}, false, skillLimit(fmt.Sprintf("you keep %d skills here, the most that one person may; remove one first", count))
	case held > MaxSkillBytes, kept > MaxSkillFiles:
		return Skill{}, false, skillLimit(fmt.Sprintf("with it your skills would have %d files and %s together, and one person keeps at most %d files and %s; remove one first, or make it smaller",
			kept, skillconfig.SizeText(held), MaxSkillFiles, skillconfig.SizeText(MaxSkillBytes)))
	}

	now := time.Now().UTC()
	if known {
		next, err = scanSkill(tx.QueryRowContext(ctx, `UPDATE skills SET description=?, digest=?, enabled=?, revision=revision+1, date_updated=?, date_erased=NULL,
			date_created=CASE WHEN date_erased IS NULL THEN date_created ELSE ? END WHERE id=? RETURNING `+skillColumns,
			next.Description, next.Digest, next.Enabled, now, now, prev.ID.String()))
	} else {
		var id uuid.UUID
		if id, err = uuid.NewV7(); err != nil {
			return Skill{}, false, err
		}
		next, err = scanSkill(tx.QueryRowContext(ctx, `INSERT INTO skills (`+skillColumns+`) VALUES (?,?,?,?,?,?,1,?,?,NULL) RETURNING `+skillColumns,
			id.String(), owner.String(), name, next.Description, next.Digest, next.Enabled, now, now))
	}
	if err != nil {
		return Skill{}, false, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM skill_files WHERE skill=?`, next.ID.String()); err != nil {
		return Skill{}, false, err
	}
	for _, f := range files {
		// A nil slice would be NULL.
		if _, err = tx.ExecContext(ctx, `INSERT INTO skill_files (skill, path, data, executable) VALUES (?,?,?,?)`,
			next.ID.String(), f.Path, append([]byte{}, f.Data...), f.Executable); err != nil {
			return Skill{}, false, err
		}
	}
	return next, created, tx.Commit()
}

// EnableSkill switches a skill's default.
func (s *Store) EnableSkill(ctx context.Context, owner uuid.UUID, name string, enabled bool) (Skill, error) {
	v, err := scanSkill(s.db.QueryRowContext(ctx, `UPDATE skills SET date_updated=CASE WHEN enabled=? THEN date_updated ELSE ? END,
		revision=revision+(enabled<>?), enabled=? WHERE owner=? AND name=? AND date_erased IS NULL RETURNING `+skillColumns,
		enabled, time.Now().UTC(), enabled, enabled, owner.String(), name))
	if errors.Is(err, sql.ErrNoRows) {
		return Skill{}, ErrNoSkill
	}
	return v, err
}

// EraseSkill removes a skill and its files. What nodes hold of it is for whoever
// reads [Store.NodeSkills] to take away; a node it was never brought to, or that
// was decided to keep its own, holds nothing of it.
func (s *Store) EraseSkill(ctx context.Context, owner uuid.UUID, name string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	var id string
	err = tx.QueryRowContext(ctx, `UPDATE skills SET date_erased=?, date_updated=?, revision=revision+1 WHERE owner=? AND name=? AND date_erased IS NULL RETURNING id`,
		now, now, owner.String(), name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNoSkill
	}
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM skill_files WHERE skill=?`, id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM node_skills WHERE skill=? AND (status=? OR (applied_digest='' AND offered_digest=''))`, id, SkillKept); err != nil {
		return err
	}
	if err = pruneSkills(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// pruneSkills forgets removed skills that no node is known to hold.
func pruneSkills(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM skills WHERE date_erased IS NOT NULL AND NOT EXISTS (SELECT 1 FROM node_skills WHERE skill=skills.id)`)
	return err
}

// Skills answers a user's skills by name, removed ones that a node may still
// hold among them.
func (s *Store) Skills(ctx context.Context, owner uuid.UUID) ([]Skill, error) {
	return collect(ctx, s.db, scanSkill, `SELECT `+skillColumns+` FROM skills WHERE owner=? ORDER BY name`, owner.String())
}

// SkillFiles answers a skill as it is now with its files, or [ErrNoSkill] for
// one that was removed.
func (s *Store) SkillFiles(ctx context.Context, id uuid.UUID) (Skill, []skillconfig.File, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Skill{}, nil, err
	}
	defer tx.Rollback()
	v, err := scanSkill(tx.QueryRowContext(ctx, `SELECT `+skillColumns+` FROM skills WHERE id=? AND date_erased IS NULL`, id.String()))
	if errors.Is(err, sql.ErrNoRows) {
		return Skill{}, nil, ErrNoSkill
	}
	if err != nil {
		return Skill{}, nil, err
	}
	files, err := collect(ctx, tx, func(row scanner) (f skillconfig.File, err error) {
		return f, row.Scan(&f.Path, &f.Data, &f.Executable)
	}, `SELECT path, data, executable FROM skill_files WHERE skill=? ORDER BY path`, id.String())
	return v, files, err
}

// NodeSkills answers what is known of a user's skills at their nodes.
func (s *Store) NodeSkills(ctx context.Context, owner uuid.UUID) ([]NodeSkill, error) {
	return collect(ctx, s.db, scanNodeSkill, `SELECT `+nodeSkillColumns+` FROM node_skills WHERE skill IN (SELECT id FROM skills WHERE owner=?)`, owner.String())
}

// RecordNodeSkill replaces what is known of a skill at a node, and answers the
// record to replace next. It is [ErrStale] when the record is not the one v was
// read as, or when the skill is not at v.Revision any more.
func (s *Store) RecordNodeSkill(ctx context.Context, v NodeSkill) (NodeSkill, error) {
	out, err := scanNodeSkill(mirroredSkills.record(ctx, s.db, nodeRecord{node: v.Node, item: v.Skill, status: v.Status, revision: v.Revision,
		applied: v.Applied, offered: v.Offered, held: v.Held, err: v.Error, version: v.version}, nodeSkillColumns))
	if errors.Is(err, sql.ErrNoRows) {
		return NodeSkill{}, ErrStale
	}
	return out, err
}

// ForgetNodeSkill says a node holds nothing of a removed skill any more. It is
// [ErrStale] when the skill was made again or a decision was made meanwhile.
func (s *Store) ForgetNodeSkill(ctx context.Context, v NodeSkill) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = affected(tx.ExecContext(ctx, `DELETE FROM node_skills WHERE node=? AND skill=? AND version=?
		AND EXISTS (SELECT 1 FROM skills WHERE id=skill AND date_erased IS NOT NULL)`, v.Node.String(), v.Skill.String(), v.version))(ErrStale); err != nil {
		return err
	}
	if err = pruneSkills(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// DecideNodeSkill is an owner's answer to a conflict; see [mirrored.decide].
func (s *Store) DecideNodeSkill(ctx context.Context, owner, node uuid.UUID, name string, keep bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	skill, err := scanSkill(tx.QueryRowContext(ctx, `SELECT `+skillColumns+` FROM skills WHERE owner=? AND name=?`, owner.String(), name))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNoSkill
	}
	if err != nil {
		return err
	}
	if keep && !skill.Erased.IsZero() {
		// Nothing is left to leave alone: the skill is the node's.
		err = affected(tx.ExecContext(ctx, `DELETE FROM node_skills WHERE node=? AND skill=? AND status IN (?,?)`, node.String(), skill.ID.String(), SkillConflict, SkillKept))(ErrNoConflict)
	} else {
		err = mirroredSkills.decide(ctx, tx, node, skill.ID, keep)
	}
	if err != nil {
		return err
	}
	if err = pruneSkills(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func scanSkill(row scanner) (Skill, error) {
	var v Skill
	var erased sql.NullTime
	err := row.Scan(&v.ID, &v.Owner, &v.Name, &v.Description, &v.Digest, &v.Enabled, &v.Revision, &v.Created, &v.Updated, &erased)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		err = fmt.Errorf("hub store: skill: %w", err)
	}
	v.Erased = erased.Time
	return v, err
}

func scanNodeSkill(row scanner) (NodeSkill, error) {
	var v NodeSkill
	err := row.Scan(&v.Node, &v.Skill, &v.Status, &v.Revision, &v.Applied, &v.Offered, &v.Held, &v.Error, &v.version, &v.Updated)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		err = fmt.Errorf("hub store: node skill: %w", err)
	}
	return v, err
}
