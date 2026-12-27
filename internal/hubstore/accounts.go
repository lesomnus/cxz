package hubstore

import (
	"context"
	"crypto/rand"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/lesomnus/cxz/internal/accounts"
)

const (
	// MaxAccounts is how many accounts a user may have in use.
	MaxAccounts = 64
	// MaxRemovedAccounts is how many removed ones are remembered besides. The
	// oldest is forgotten first, and what nodes hold of it is their own then.
	MaxRemovedAccounts = 128
)

var (
	// ErrNoAccount is an account its owner does not have, or not in the state that
	// was asked of it.
	ErrNoAccount = errors.New("hub store: no such account")
	// ErrAccountLimit is an account there is no room for.
	ErrAccountLimit = errors.New("hub store: too many accounts")
	// ErrAliasTaken is an alias another account of the user's has, be it a removed
	// one.
	ErrAliasTaken = errors.New("hub store: the alias is taken")
	// ErrAccountExists is a profile key the user already has an account in use for.
	ErrAccountExists = errors.New("hub store: the account is there already")
	// ErrAnotherAccount is a profile key that stands for an account of another
	// agent or backend, which are what never changes about one.
	ErrAnotherAccount = errors.New("hub store: the key belongs to an account of another kind")
)

// Account is what the hub keeps of an account of somebody's: what describes it,
// and never a login. Key is the profile key every node is given, and what makes
// it one account everywhere. Revision moves with every change to it.
type Account struct {
	ID, Owner          uuid.UUID
	Key                string
	Alias, Name, Desc  string
	Agent, AuthBackend string
	// LoginIdentity is the provider account it is pinned to, as nodes compare
	// those, and empty while no node has told of one.
	LoginIdentity    string
	Revision         int64
	Created, Updated time.Time
	// Erased is when it was removed, and zero while it is in use.
	Erased time.Time
}

// State is how a node has the account when it has it as the hub does.
func (v Account) State() AccountState {
	return AccountState{Alias: v.Alias, Name: v.Name, Desc: v.Desc, Agent: v.Agent, AuthBackend: v.AuthBackend, LoginIdentity: v.LoginIdentity}
}

// AccountState is an account as a node has it, or is to have it. The zero value
// is no account.
type AccountState struct {
	Alias         string `json:"alias"`
	Name          string `json:"name"`
	Desc          string `json:"desc,omitempty"`
	Agent         string `json:"agent"`
	AuthBackend   string `json:"auth_backend"`
	LoginIdentity string `json:"login_identity,omitempty"`
	Retired       bool   `json:"retired,omitempty"`
}

func (v AccountState) Value() (driver.Value, error) {
	if v == (AccountState{}) {
		return "", nil
	}
	raw, err := json.Marshal(v)
	return string(raw), err
}

func (v *AccountState) Scan(from any) error {
	raw, ok := from.(string)
	if !ok {
		return fmt.Errorf("an account state is not %T", from)
	}
	*v = AccountState{}
	if raw == "" {
		return nil
	}
	return json.Unmarshal([]byte(raw), v)
}

// NodeAccount is what the hub knows of one account at one node.
type NodeAccount struct {
	Node, Account uuid.UUID
	// Excluded is its owner's word that the account is not to be used on this
	// node. Unlike the rest it is not found out, so a node that is away or
	// attaches anew does not undo it.
	Excluded bool
	Status   string
	// Revision is the revision of the account this speaks of.
	Revision int64
	// Applied is what the node last had from the hub, and Offered what it was last
	// sent. They differ when the answer was lost, and then what the node has is
	// either of them. Anything else was decided there.
	Applied, Offered AccountState
	// Held is what the node had when it was found in conflict, and nothing when
	// what is in the way is another account.
	Held    AccountState
	Error   string
	Updated time.Time
	version int64
}

// Given reports whether the hub ever gave the node the account, or may have.
func (v NodeAccount) Given() bool {
	return v.Applied != (AccountState{}) || v.Offered != (AccountState{})
}

const (
	accountColumns     = `id, owner, profile_key, alias, name, description, agent, auth_backend, login_identity, revision, date_created, date_updated, date_erased`
	nodeAccountColumns = `node, account, excluded, status, revision, applied_state, offered_state, node_state, last_error, version, date_updated`
)

var mirroredAccounts = mirrored{"accounts", "account", "node_accounts", "applied_state", "offered_state", "node_state"}

// newProfileKey is a key for an account that is made at the hub. It looks like an
// alias, as nodes want it, and is not derived from one: a node uses the first
// alias of an account of its own as that one's key, and the two must not be taken
// for one another.
func newProfileKey() string {
	var raw [16]byte
	_, _ = rand.Read(raw[:]) // never fails; see crypto/rand
	return "hub-" + hex.EncodeToString(raw[:])
}

// AddAccount makes an account of what v says of alias, name, description, agent
// and backend. What it is given has to be what a node takes.
func (s *Store) AddAccount(ctx context.Context, owner uuid.UUID, v Account) (Account, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Account{}, err
	}
	defer tx.Rollback()
	v.Key, v.LoginIdentity = newProfileKey(), ""
	if v, err = insertAccount(ctx, tx, owner, v); err != nil {
		return Account{}, err
	}
	return v, tx.Commit()
}

func insertAccount(ctx context.Context, tx *sql.Tx, owner uuid.UUID, v Account) (Account, error) {
	if err := roomForAccount(ctx, tx, owner); err != nil {
		return Account{}, err
	}
	if err := aliasFree(ctx, tx, owner, v.Key, v.Alias); err != nil {
		return Account{}, err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return Account{}, err
	}
	now := time.Now().UTC()
	return scanAccount(tx.QueryRowContext(ctx, `INSERT INTO accounts (`+accountColumns+`) VALUES (?,?,?,?,?,?,?,?,?,1,?,?,NULL) RETURNING `+accountColumns,
		id.String(), owner.String(), v.Key, v.Alias, v.Name, v.Desc, v.Agent, v.AuthBackend, v.LoginIdentity, now, now))
}

func roomForAccount(ctx context.Context, tx *sql.Tx, owner uuid.UUID) error {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM accounts WHERE owner=? AND date_erased IS NULL`, owner.String()).Scan(&n)
	if err == nil && n >= MaxAccounts {
		err = ErrAccountLimit
	}
	return err
}

// aliasFree is about removed accounts too. A node keeps a retired account under
// its alias, so another of that alias could not be brought there.
func aliasFree(ctx context.Context, tx *sql.Tx, owner uuid.UUID, key, alias string) error {
	var taken bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM accounts WHERE owner=? AND alias=? AND profile_key<>?)`, owner.String(), alias, key).Scan(&taken)
	if err == nil && taken {
		err = ErrAliasTaken
	}
	return err
}

func accountOf(ctx context.Context, tx *sql.Tx, owner uuid.UUID, key string) (Account, error) {
	v, err := scanAccount(tx.QueryRowContext(ctx, `SELECT `+accountColumns+` FROM accounts WHERE owner=? AND profile_key=?`, owner.String(), key))
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrNoAccount
	}
	return v, err
}

// AccountPatch is what to change of an account; nil is as it is.
type AccountPatch struct {
	Alias, Name, Desc *string
	// Unpin forgets which provider account it is, for the next login to say.
	Unpin bool
}

// PatchAccount changes what describes an account, be it a removed one, whose
// alias can so be freed.
func (s *Store) PatchAccount(ctx context.Context, owner uuid.UUID, key string, patch AccountPatch) (Account, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Account{}, err
	}
	defer tx.Rollback()
	prev, err := accountOf(ctx, tx, owner, key)
	if err != nil {
		return Account{}, err
	}
	next := prev
	for _, f := range []struct {
		to   *string
		from *string
	}{{&next.Alias, patch.Alias}, {&next.Name, patch.Name}, {&next.Desc, patch.Desc}} {
		if f.from != nil {
			*f.to = *f.from
		}
	}
	if patch.Unpin {
		next.LoginIdentity = ""
	}
	if next == prev {
		return prev, nil
	}
	if next, err = writeAccount(ctx, tx, next); err != nil {
		return Account{}, err
	}
	return next, tx.Commit()
}

// writeAccount stores what may change of an account that is there.
func writeAccount(ctx context.Context, tx *sql.Tx, v Account) (Account, error) {
	if err := aliasFree(ctx, tx, v.Owner, v.Key, v.Alias); err != nil {
		return Account{}, err
	}
	erased := sql.NullTime{Time: v.Erased, Valid: !v.Erased.IsZero()}
	return scanAccount(tx.QueryRowContext(ctx, `UPDATE accounts SET alias=?, name=?, description=?, auth_backend=?, login_identity=?, date_erased=?, revision=revision+1, date_updated=? WHERE id=? RETURNING `+accountColumns,
		v.Alias, v.Name, v.Desc, v.AuthBackend, v.LoginIdentity, erased, time.Now().UTC(), v.ID.String()))
}

// EraseAccount takes an account out of use. It is remembered, since the nodes
// keep theirs, and may be restored.
func (s *Store) EraseAccount(ctx context.Context, owner uuid.UUID, key string) error {
	return s.turnAccount(ctx, owner, key, time.Now().UTC())
}

// RestoreAccount puts a removed account back in use, as the one it was.
func (s *Store) RestoreAccount(ctx context.Context, owner uuid.UUID, key string) error {
	return s.turnAccount(ctx, owner, key, time.Time{})
}

func (s *Store) turnAccount(ctx context.Context, owner uuid.UUID, key string, erased time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	v, err := accountOf(ctx, tx, owner, key)
	if err != nil {
		return err
	}
	if v.Erased.IsZero() == erased.IsZero() {
		return ErrNoAccount
	}
	if erased.IsZero() {
		if err = roomForAccount(ctx, tx, owner); err != nil {
			return err
		}
	}
	v.Erased = erased
	if _, err = writeAccount(ctx, tx, v); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM accounts WHERE id IN (SELECT id FROM accounts WHERE owner=? AND date_erased IS NOT NULL ORDER BY date_erased DESC, id DESC LIMIT -1 OFFSET ?)`,
		owner.String(), MaxRemovedAccounts); err != nil {
		return err
	}
	return tx.Commit()
}

// AdoptAccount keeps at the hub what a node has under a key, as the node has it.
// The key stays the one it is, so at the node it is the same account as before,
// and the hub's from now on. One that is retired there is excluded there, and in
// use everywhere else. A removed account of that key comes back with it.
func (s *Store) AdoptAccount(ctx context.Context, owner, node uuid.UUID, key string, held AccountState) (Account, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Account{}, err
	}
	defer tx.Rollback()
	v, err := accountOf(ctx, tx, owner, key)
	switch {
	case errors.Is(err, ErrNoAccount):
		v, err = insertAccount(ctx, tx, owner, Account{Key: key, Alias: held.Alias, Name: held.Name, Desc: held.Desc, Agent: held.Agent, AuthBackend: held.AuthBackend, LoginIdentity: held.LoginIdentity})
	case err != nil:
	case v.Erased.IsZero():
		err = ErrAccountExists
	case !accounts.SameAccount(v.Agent, v.AuthBackend, held.Agent, held.AuthBackend):
		err = ErrAnotherAccount
	default:
		if err = roomForAccount(ctx, tx, owner); err == nil {
			v.Alias, v.Name, v.Desc, v.AuthBackend, v.LoginIdentity, v.Erased = held.Alias, held.Name, held.Desc, held.AuthBackend, held.LoginIdentity, time.Time{}
			v, err = writeAccount(ctx, tx, v)
		}
	}
	if err != nil {
		return Account{}, err
	}
	if err = affected(tx.ExecContext(ctx, `INSERT INTO node_accounts (`+nodeAccountColumns+`)
		SELECT id, ?, ?, ?, ?, ?, ?, '', '', 1, ? FROM nodes WHERE id=? AND owner=?
		ON CONFLICT (node, account) DO UPDATE SET excluded=excluded.excluded, status=excluded.status, revision=excluded.revision, applied_state=excluded.applied_state,
			offered_state=excluded.offered_state, node_state='', last_error='', version=version+1, date_updated=excluded.date_updated`,
		v.ID.String(), held.Retired, StatusSynced, v.Revision, held, held, time.Now().UTC(), node.String(), owner.String()))(ErrNoNode); err != nil {
		return Account{}, err
	}
	return v, tx.Commit()
}

// Accounts answers a user's accounts by alias, removed ones among them.
func (s *Store) Accounts(ctx context.Context, owner uuid.UUID) ([]Account, error) {
	return collect(ctx, s.db, scanAccount, `SELECT `+accountColumns+` FROM accounts WHERE owner=? ORDER BY alias`, owner.String())
}

// NodeAccounts answers what is known of a user's accounts at their nodes.
func (s *Store) NodeAccounts(ctx context.Context, owner uuid.UUID) ([]NodeAccount, error) {
	return collect(ctx, s.db, scanNodeAccount, `SELECT `+nodeAccountColumns+` FROM node_accounts WHERE account IN (SELECT id FROM accounts WHERE owner=?)`, owner.String())
}

// RecordNodeAccount replaces what was found out of an account at a node, which
// Excluded is not part of, and answers the record to replace next. It is
// [ErrStale] when the record is not the one v was read as, or when the account is
// not at v.Revision any more.
func (s *Store) RecordNodeAccount(ctx context.Context, v NodeAccount) (NodeAccount, error) {
	return recordNodeAccount(ctx, s.db, v)
}

func recordNodeAccount(ctx context.Context, db querier, v NodeAccount) (NodeAccount, error) {
	out, err := scanNodeAccount(mirroredAccounts.record(ctx, db, nodeRecord{node: v.Node, item: v.Account, status: v.Status, revision: v.Revision,
		applied: v.Applied, offered: v.Offered, held: v.Held, err: v.Error, version: v.version}, nodeAccountColumns))
	if errors.Is(err, sql.ErrNoRows) {
		return NodeAccount{}, ErrStale
	}
	return out, err
}

// PinAccount keeps which provider account a login on a node turned out to be of,
// unless that is known already. held is what the node has since, and is the hub's
// with the pin that is new in it. v is as in [Store.RecordNodeAccount].
func (s *Store) PinAccount(ctx context.Context, v NodeAccount, held AccountState) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = affected(tx.ExecContext(ctx, `UPDATE accounts SET login_identity=?, revision=revision+1, date_updated=? WHERE id=? AND revision=? AND login_identity=''`,
		held.LoginIdentity, time.Now().UTC(), v.Account.String(), v.Revision))(ErrStale); err != nil {
		return err
	}
	v.Revision++
	v.Status, v.Applied, v.Offered, v.Held, v.Error = StatusPending, held, held, AccountState{}, ""
	if _, err = recordNodeAccount(ctx, tx, v); err != nil {
		return err
	}
	return tx.Commit()
}

// DecideNodeAccount is an owner's answer to a conflict; see [mirrored.decide].
func (s *Store) DecideNodeAccount(ctx context.Context, owner, node uuid.UUID, key string, keep bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	v, err := accountOf(ctx, tx, owner, key)
	if err != nil {
		return err
	}
	if err = mirroredAccounts.decide(ctx, tx, node, v.ID, keep); err != nil {
		return err
	}
	return tx.Commit()
}

// ExcludeNodeAccount says whether an account is not to be used on a node. What is
// there of it is for whoever reads [Store.NodeAccounts] to change. A conflict with
// what the node has stays one; with another account in the way there is none left,
// since nothing is to be brought there.
func (s *Store) ExcludeNodeAccount(ctx context.Context, owner, node uuid.UUID, key string, excluded bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	v, err := accountOf(ctx, tx, owner, key)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if err = affected(tx.ExecContext(ctx, `INSERT INTO node_accounts (`+nodeAccountColumns+`)
		SELECT id, ?, ?, '', 0, '', '', '', '', 1, ? FROM nodes WHERE id=? AND owner=?
		ON CONFLICT (node, account) DO UPDATE SET excluded=excluded.excluded, last_error='', version=version+1, date_updated=excluded.date_updated,
			status=CASE WHEN applied_state='' AND offered_state='' AND node_state='' THEN '' WHEN status IN (?,?) THEN status ELSE ? END`,
		v.ID.String(), excluded, now, node.String(), owner.String(), StatusConflict, StatusKept, StatusPending))(ErrNoNode); err != nil {
		return err
	}
	return tx.Commit()
}

func scanAccount(row scanner) (Account, error) {
	var v Account
	var erased sql.NullTime
	err := row.Scan(&v.ID, &v.Owner, &v.Key, &v.Alias, &v.Name, &v.Desc, &v.Agent, &v.AuthBackend, &v.LoginIdentity, &v.Revision, &v.Created, &v.Updated, &erased)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		err = fmt.Errorf("hub store: account: %w", err)
	}
	v.Erased = erased.Time
	return v, err
}

func scanNodeAccount(row scanner) (NodeAccount, error) {
	var v NodeAccount
	err := row.Scan(&v.Node, &v.Account, &v.Excluded, &v.Status, &v.Revision, &v.Applied, &v.Offered, &v.Held, &v.Error, &v.version, &v.Updated)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		err = fmt.Errorf("hub store: node account: %w", err)
	}
	return v, err
}
