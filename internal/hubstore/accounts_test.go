package hubstore

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/lesomnus/cxz/internal/accounts"
)

func addAccount(t *testing.T, s *Store, owner uuid.UUID, alias string) Account {
	t.Helper()
	v, err := s.AddAccount(t.Context(), owner, Account{Alias: alias, Name: strings.ToUpper(alias), Agent: "claude", AuthBackend: "project-local-oauth"})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// nodeAccount is the only record there is.
func nodeAccount(t *testing.T, s *Store, owner uuid.UUID) NodeAccount {
	t.Helper()
	all, err := s.NodeAccounts(t.Context(), owner)
	if err != nil || len(all) != 1 {
		t.Fatalf("%+v %v", all, err)
	}
	return all[0]
}

func TestAnEarlierStoreGainsAccounts(t *testing.T) {
	dir := t.TempDir()
	all := migrations
	t.Cleanup(func() { migrations = all })
	migrations = all[:5]
	s := open(t, dir)
	alice := user(t, s, "alice")
	node := makeNode(t, s, alice.ID, "box")
	skill, _ := put(t, s, alice.ID, "review", "one", nil)
	s.Close()
	migrations = all
	s = open(t, dir)
	if skills, err := s.Skills(t.Context(), alice.ID); err != nil || len(skills) != 1 || skills[0] != skill {
		t.Fatalf("%+v %v", skills, err)
	}
	v := addAccount(t, s, alice.ID, "work")
	if _, err := s.RecordNodeAccount(t.Context(), NodeAccount{Node: node, Account: v.ID, Status: StatusSynced, Revision: v.Revision}); err != nil {
		t.Fatal(err)
	}
}

func TestAnAccountIsKeptPerOwnerUnderOneKey(t *testing.T) {
	s := open(t, t.TempDir())
	alice, bob := user(t, s, "alice"), user(t, s, "bob")
	work := addAccount(t, s, alice.ID, "work")
	if err := accounts.ValidateProfileKey(work.Key); err != nil || work.Revision != 1 || !work.Erased.IsZero() {
		t.Fatalf("%+v %v", work, err)
	}
	if theirs := addAccount(t, s, bob.ID, "work"); theirs.Key == work.Key {
		t.Fatal("one key for two people")
	}
	if _, err := s.AddAccount(t.Context(), alice.ID, Account{Alias: "work"}); !errors.Is(err, ErrAliasTaken) {
		t.Fatal(err)
	}
	play := addAccount(t, s, alice.ID, "play")
	alias, name := "job", "Job"
	if same, err := s.PatchAccount(t.Context(), alice.ID, work.Key, AccountPatch{Name: &work.Name, Unpin: true}); err != nil || same != work {
		t.Fatalf("nothing changed and it did: %+v %v", same, err)
	}
	job, err := s.PatchAccount(t.Context(), alice.ID, work.Key, AccountPatch{Alias: &alias, Name: &name})
	if err != nil || job.Key != work.Key || job.ID != work.ID || job.Alias != alias || job.Name != name || job.Revision != 2 {
		t.Fatalf("%+v %v", job, err)
	}
	if _, err = s.PatchAccount(t.Context(), alice.ID, play.Key, AccountPatch{Alias: &alias}); !errors.Is(err, ErrAliasTaken) {
		t.Fatal(err)
	}

	// Removed, it is remembered with its key and alias, and is not another when it
	// is back.
	if err = s.EraseAccount(t.Context(), alice.ID, work.Key); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AddAccount(t.Context(), alice.ID, Account{Alias: alias}); !errors.Is(err, ErrAliasTaken) {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"erased twice":            s.EraseAccount(t.Context(), alice.ID, work.Key),
		"restored though in use":  s.RestoreAccount(t.Context(), alice.ID, play.Key),
		"somebody else's":         s.RestoreAccount(t.Context(), bob.ID, work.Key),
		"somebody else's, in use": s.EraseAccount(t.Context(), bob.ID, play.Key),
	} {
		if !errors.Is(err, ErrNoAccount) {
			t.Fatal(name, err)
		}
	}
	if err = s.RestoreAccount(t.Context(), alice.ID, work.Key); err != nil {
		t.Fatal(err)
	}
	all, err := s.Accounts(t.Context(), alice.ID)
	if err != nil || len(all) != 2 || all[0].ID != work.ID || all[0].Key != work.Key || !all[0].Erased.IsZero() || all[0].Revision != 4 {
		t.Fatalf("%+v %v", all, err)
	}
}

func TestAccountsAreLimitedPerOwner(t *testing.T) {
	s := open(t, t.TempDir())
	alice := user(t, s, "alice")
	node := makeNode(t, s, alice.ID, "box")
	for i := range MaxAccounts {
		addAccount(t, s, alice.ID, fmt.Sprintf("a%d", i))
	}
	if _, err := s.AddAccount(t.Context(), alice.ID, Account{Alias: "more"}); !errors.Is(err, ErrAccountLimit) {
		t.Fatal(err)
	}
	if _, err := s.AdoptAccount(t.Context(), alice.ID, node, "more", AccountState{Alias: "more"}); !errors.Is(err, ErrAccountLimit) {
		t.Fatal(err)
	}
	// Removing one makes room, which restoring it needs again. The oldest removed
	// ones are forgotten.
	all, err := s.Accounts(t.Context(), alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	first := all[0]
	if err = s.EraseAccount(t.Context(), alice.ID, first.Key); err != nil {
		t.Fatal(err)
	}
	last := addAccount(t, s, alice.ID, "more")
	if err = s.RestoreAccount(t.Context(), alice.ID, first.Key); !errors.Is(err, ErrAccountLimit) {
		t.Fatal(err)
	}
	for i := range MaxRemovedAccounts {
		if err = s.EraseAccount(t.Context(), alice.ID, last.Key); err != nil {
			t.Fatal(err)
		}
		last = addAccount(t, s, alice.ID, fmt.Sprintf("r%d", i))
	}
	if all, err = s.Accounts(t.Context(), alice.ID); err != nil || len(all) != MaxAccounts+MaxRemovedAccounts {
		t.Fatal(len(all), err)
	}
	if err = s.RestoreAccount(t.Context(), alice.ID, first.Key); !errors.Is(err, ErrNoAccount) {
		t.Fatal(err)
	}
}

// What a pass over a node found is not recorded over what happened meanwhile.
func TestARecordOfANodesAccountIsNotWrittenOverAnother(t *testing.T) {
	s := open(t, t.TempDir())
	alice, bob := user(t, s, "alice"), user(t, s, "bob")
	node, theirs := makeNode(t, s, alice.ID, "box"), makeNode(t, s, bob.ID, "box")
	v := addAccount(t, s, alice.ID, "work")
	mine := v.State()
	mine.Name, mine.Retired, mine.LoginIdentity = "Mine", true, "pin"
	first := NodeAccount{Node: node, Account: v.ID, Status: StatusConflict, Revision: v.Revision, Applied: v.State(), Held: mine}
	st, err := s.RecordNodeAccount(t.Context(), first)
	if err != nil || st.Held != mine || st.Applied != v.State() || st.Offered != (AccountState{}) || st.Status != StatusConflict {
		t.Fatalf("%+v %v", st, err)
	}
	stale := func(name string, v NodeAccount) {
		t.Helper()
		if _, err := s.RecordNodeAccount(t.Context(), v); !errors.Is(err, ErrStale) {
			t.Fatalf("%s: %v", name, err)
		}
		if err := s.PinAccount(t.Context(), v, mine); !errors.Is(err, ErrStale) {
			t.Fatalf("%s: pinned: %v", name, err)
		}
	}
	stale("made twice", first)
	stale("another owner's node", NodeAccount{Node: theirs, Account: v.ID, Status: StatusSynced, Revision: v.Revision})
	stale("a node that is gone", NodeAccount{Node: uuid.New(), Account: v.ID, Status: StatusSynced, Revision: v.Revision})
	if err = s.DecideNodeAccount(t.Context(), alice.ID, node, v.Key, false); err != nil {
		t.Fatal(err)
	}
	stale("decided meanwhile", st)
	st = nodeAccount(t, s, alice.ID)
	if st.Status != StatusPending || st.Applied != mine {
		t.Fatalf("%+v", st)
	}
	if err = s.ExcludeNodeAccount(t.Context(), alice.ID, node, v.Key, true); err != nil {
		t.Fatal(err)
	}
	stale("excluded meanwhile", st)
	st = nodeAccount(t, s, alice.ID)
	if err = s.EraseAccount(t.Context(), alice.ID, v.Key); err != nil {
		t.Fatal(err)
	}
	stale("removed meanwhile", st)
	for name, got := range map[string]error{
		"nothing to decide":    s.DecideNodeAccount(t.Context(), alice.ID, node, v.Key, true),
		"somebody else's node": s.DecideNodeAccount(t.Context(), alice.ID, theirs, v.Key, true),
	} {
		if !errors.Is(got, ErrNoConflict) {
			t.Fatal(name, got)
		}
	}
	if err = s.DecideNodeAccount(t.Context(), bob.ID, node, v.Key, true); !errors.Is(err, ErrNoAccount) {
		t.Fatal(err)
	}
}

func TestExcludingOutlivesWhatIsFoundOut(t *testing.T) {
	s := open(t, t.TempDir())
	alice, bob := user(t, s, "alice"), user(t, s, "bob")
	node, theirs := makeNode(t, s, alice.ID, "box"), makeNode(t, s, bob.ID, "box")
	v := addAccount(t, s, alice.ID, "work")
	exclude := func(excluded bool, status string) NodeAccount {
		t.Helper()
		if err := s.ExcludeNodeAccount(t.Context(), alice.ID, node, v.Key, excluded); err != nil {
			t.Fatal(err)
		}
		st := nodeAccount(t, s, alice.ID)
		if st.Excluded != excluded || st.Status != status {
			t.Fatalf("%+v", st)
		}
		return st
	}
	record := func(st NodeAccount) {
		t.Helper()
		st.Revision = v.Revision
		if got, err := s.RecordNodeAccount(t.Context(), st); err != nil || got.Excluded != st.Excluded {
			t.Fatalf("%+v %v", got, err)
		}
	}
	// Before anything is known of the node, and while another account is in the
	// way there, nothing is left to be done.
	st := exclude(true, "")
	exclude(false, "")
	st = exclude(true, "")
	st.Status = StatusConflict
	record(st)
	st = exclude(true, "")
	// What is there has to follow, except what was decided or is to be.
	st.Status, st.Applied = StatusSynced, v.State()
	record(st)
	st = exclude(false, StatusPending)
	st.Status, st.Held = StatusConflict, v.State()
	record(st)
	exclude(true, StatusConflict)
	if err := s.DecideNodeAccount(t.Context(), alice.ID, node, v.Key, true); err != nil {
		t.Fatal(err)
	}
	exclude(false, StatusKept)

	if err := s.ExcludeNodeAccount(t.Context(), alice.ID, theirs, v.Key, true); !errors.Is(err, ErrNoNode) {
		t.Fatal(err)
	}
	if err := s.ExcludeNodeAccount(t.Context(), bob.ID, theirs, v.Key, true); !errors.Is(err, ErrNoAccount) {
		t.Fatal(err)
	}
}

func TestAnAdoptedAccountKeepsItsKey(t *testing.T) {
	s := open(t, t.TempDir())
	alice, bob := user(t, s, "alice"), user(t, s, "bob")
	node, theirs := makeNode(t, s, alice.ID, "box"), makeNode(t, s, bob.ID, "box")
	held := AccountState{Alias: "job", Name: "Job", Desc: "d", Agent: "claude", AuthBackend: "project-local-oauth", LoginIdentity: "pin"}
	v, err := s.AdoptAccount(t.Context(), alice.ID, node, "work", held)
	if err != nil || v.Key != "work" || v.State() != held {
		t.Fatalf("%+v %v", v, err)
	}
	if st := nodeAccount(t, s, alice.ID); st.Status != StatusSynced || st.Applied != held || st.Excluded || st.Revision != v.Revision {
		t.Fatalf("%+v", st)
	}
	refused := func(name string, node uuid.UUID, key string, held AccountState, want error) {
		t.Helper()
		if _, err := s.AdoptAccount(t.Context(), alice.ID, node, key, held); !errors.Is(err, want) {
			t.Fatal(name, err)
		}
	}
	other := held
	other.Alias = "other"
	refused("twice", node, "work", held, ErrAccountExists)
	refused("the alias of another", node, "work-2", held, ErrAliasTaken)
	refused("from somebody else's node", theirs, "work-2", other, ErrNoNode)
	if all, err := s.Accounts(t.Context(), alice.ID); err != nil || len(all) != 1 {
		t.Fatalf("%+v %v", all, err)
	}

	// A removed one of that key is the same account, back in use.
	if err = s.EraseAccount(t.Context(), alice.ID, "work"); err != nil {
		t.Fatal(err)
	}
	other.Agent = "codex"
	refused("another agent", node, "work", other, ErrAnotherAccount)
	other.Agent, other.Retired = held.Agent, true
	again, err := s.AdoptAccount(t.Context(), alice.ID, node, "work", other)
	if err != nil || again.ID != v.ID || again.Alias != "other" || !again.Erased.IsZero() {
		t.Fatalf("%+v %v", again, err)
	}
	if st := nodeAccount(t, s, alice.ID); !st.Excluded || st.Applied != other {
		t.Fatalf("%+v", st)
	}
}

func TestAnAccountIsPinnedOnce(t *testing.T) {
	s := open(t, t.TempDir())
	alice := user(t, s, "alice")
	node := makeNode(t, s, alice.ID, "box")
	v := addAccount(t, s, alice.ID, "work")
	held := v.State()
	held.LoginIdentity = "one"
	if err := s.PinAccount(t.Context(), NodeAccount{Node: node, Account: v.ID, Revision: v.Revision}, held); err != nil {
		t.Fatal(err)
	}
	st := nodeAccount(t, s, alice.ID)
	if st.Applied != held || st.Revision != v.Revision+1 {
		t.Fatalf("%+v", st)
	}
	held.LoginIdentity = "two"
	if err := s.PinAccount(t.Context(), st, held); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	unpinned, err := s.PatchAccount(t.Context(), alice.ID, v.Key, AccountPatch{Unpin: true})
	if err != nil || unpinned.LoginIdentity != "" || unpinned.Revision != v.Revision+2 {
		t.Fatalf("%+v %v", unpinned, err)
	}
}
