package hubstore

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func open(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestASignInKeepsWhoSomebodyIs(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state dir", "hub")
	s := open(t, dir)
	before := time.Now()
	alice := SignIn{Issuer: "https://idp.example", Subject: "1", Email: "alice@example.com", Name: "Alice"}
	first, err := s.SignIn(t.Context(), alice)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID.Version() != 7 || first.Email != alice.Email || first.Name != alice.Name || first.Admin {
		t.Fatalf("%+v", first)
	}
	if first.Created.Before(before) || !first.Created.Equal(first.LastSeen) {
		t.Fatalf("times: %+v", first)
	}
	for _, tc := range []struct {
		name string
		v    SignIn
		same bool
	}{
		{"what the provider says of them changes", SignIn{Issuer: alice.Issuer, Subject: "1", Email: "a@example.com", Name: "A", Admin: true}, true},
		{"another subject with the same email", SignIn{Issuer: alice.Issuer, Subject: "2", Email: alice.Email}, false},
		{"the same subject at another issuer", SignIn{Issuer: "https://other.example", Subject: "1", Email: alice.Email}, false},
	} {
		got, err := s.SignIn(t.Context(), tc.v)
		if err != nil {
			t.Fatal(tc.name, err)
		}
		if (got.ID == first.ID) != tc.same || got.Email != tc.v.Email || got.Admin != tc.v.Admin {
			t.Fatalf("%s: %+v", tc.name, got)
		}
		if tc.same && (!got.Created.Equal(first.Created) || !got.LastSeen.After(first.LastSeen)) {
			t.Fatalf("%s: times %+v", tc.name, got)
		}
	}
	for _, bad := range []SignIn{{Subject: "1"}, {Issuer: "https://idp.example"}} {
		if _, err = s.SignIn(t.Context(), bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}

	// Another process finds the same people.
	s.Close()
	s = open(t, dir)
	got, err := s.User(t.Context(), first.ID)
	if err != nil || got.Subject != "1" || !got.Admin || !got.Created.Equal(first.Created) {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err = s.User(t.Context(), uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	all, err := s.Users(t.Context())
	if err != nil || len(all) != 3 || all[0].ID != first.ID {
		t.Fatalf("%+v %v", all, err)
	}
}

// What a provider says while it is refused replaces what it said, and is no
// sign-in: neither is somebody made known by it nor seen.
func TestARefusedSignInOnlyChangesWhatIsSaidOfSomebody(t *testing.T) {
	s := open(t, t.TempDir())
	alice := SignIn{Issuer: "https://idp.example", Subject: "1", Email: "alice@example.com", Name: "Alice", Admin: true, EmailVerified: EmailVerified}
	first, err := s.SignIn(t.Context(), alice)
	if err != nil || first.EmailVerified != EmailVerified {
		t.Fatalf("%+v %v", first, err)
	}
	bob, err := s.SignIn(t.Context(), SignIn{Issuer: alice.Issuer, Subject: "2", Email: "bob@example.com"})
	if err != nil || bob.EmailVerified != "" {
		t.Fatalf("%+v %v", bob, err)
	}
	for _, v := range []SignIn{
		{Issuer: alice.Issuer, Subject: "1", Email: "a@left.example", Name: "A", EmailVerified: EmailUnverified},
		{Issuer: alice.Issuer, Subject: "3", Email: "eve@example.com"},
		{Issuer: "https://other.example", Subject: "1", Email: "eve@example.com"},
	} {
		if err = s.Refused(t.Context(), v); err != nil {
			t.Fatal(err)
		}
	}
	want := first
	want.Email, want.Name, want.EmailVerified = "a@left.example", "A", EmailUnverified
	if all, err := s.Users(t.Context()); err != nil || len(all) != 2 || all[0] != want || all[1] != bob {
		t.Fatalf("%+v %v", all, err)
	}
}

// People who signed in before the hub kept whether their address was verified
// are not taken for either.
func TestWhatWasNotKeptBeforeIsNotKnown(t *testing.T) {
	dir := t.TempDir()
	released := migrations
	migrations = released[:3]
	defer func() { migrations = released }()
	s := open(t, dir)
	alice := earlierUser(t, s, "alice")
	s.Close()
	migrations = released
	s = open(t, dir)
	if got, err := s.User(t.Context(), alice.ID); err != nil || got.Email != "alice@example.com" || got.EmailVerified != "" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestTheStoreIsPrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "hub")
	s := open(t, dir)
	if _, err := s.SignIn(t.Context(), SignIn{Issuer: TokenIssuer, Subject: TokenSubject}); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{dir: 0700, filepath.Join(dir, Name): 0600, filepath.Join(dir, Name+"-wal"): 0600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Fatalf("%s is %v", path, info.Mode().Perm())
		}
	}
}

func TestAStoreFromANewerBuildIsRefused(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	if _, err := s.db.Exec(`UPDATE meta SET value='99' WHERE key='schema'`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := Open(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "newer cxz") {
		t.Fatal(err)
	}
}

// A hub that is already running gains the tables a later build adds and keeps
// its users.
func TestAStoreMovesForwardByTheStepsItLacks(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	if _, err := s.SignIn(t.Context(), SignIn{Issuer: "i", Subject: "s"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	released := migrations
	t.Cleanup(func() { migrations = released })
	migrations = append(migrations[:len(migrations):len(migrations)], []string{`CREATE TABLE later (id TEXT)`})
	s = open(t, dir)
	if _, err := s.db.Exec(`INSERT INTO later VALUES ('x')`); err != nil {
		t.Fatal(err)
	}
	if all, err := s.Users(t.Context()); err != nil || len(all) != 1 {
		t.Fatal(all, err)
	}
}
