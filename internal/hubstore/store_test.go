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

func TestHolderIdentitySurvivesProfileChanges(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state dir", "hub")
	s := open(t, dir)
	id := uuid.New()
	one, err := s.SignIn(t.Context(), SignIn{ID: id, Email: "a@example.com", Name: "Alice", Issued: time.Now()})
	if err != nil || one.ID != id || one.Issued.IsZero() {
		t.Fatal(one, err)
	}
	two, err := s.SignIn(t.Context(), SignIn{ID: id, Name: "New name"})
	if err != nil || two.ID != id || two.Email != "" || two.Name != "New name" || !two.Created.Equal(one.Created) {
		t.Fatal(two, err)
	}
	other, err := s.SignIn(t.Context(), SignIn{ID: uuid.New(), Email: one.Email})
	if err != nil || other.ID == id {
		t.Fatal(other, err)
	}
	if _, err = s.SignIn(t.Context(), SignIn{}); err == nil {
		t.Fatal("accepted a missing holder")
	}
	s.Close()
	s = open(t, dir)
	got, err := s.User(t.Context(), id)
	if err != nil || got != two || got.Admin || !got.Issued.IsZero() {
		t.Fatal(got, err)
	}
	if _, err = s.User(t.Context(), uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	all, err := s.Users(t.Context())
	if err != nil || len(all) != 2 {
		t.Fatal(all, err)
	}
}

func TestTheStoreIsPrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "hub")
	s := open(t, dir)
	if _, err := s.SignIn(t.Context(), SignIn{ID: LocalOwner}); err != nil {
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

func TestAnIncompatibleStoreIsRefused(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	if _, err := s.db.Exec(`UPDATE meta SET value='99' WHERE key='schema'`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := Open(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "fresh state_dir") {
		t.Fatal(err)
	}
}
