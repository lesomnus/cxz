package hubstore

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAStoreGainsAccessTokens(t *testing.T) {
	dir := t.TempDir()
	all := migrations
	t.Cleanup(func() { migrations = all })
	migrations = all[:4]
	s := open(t, dir)
	alice := user(t, s, "alice")
	if _, _, err := s.CreateAccessToken(t.Context(), alice.ID, "laptop", time.Hour, 5); err == nil {
		t.Fatal("the released schema already has access tokens")
	}
	s.Close()
	migrations = all
	s = open(t, dir)
	if _, _, err := s.CreateAccessToken(t.Context(), alice.ID, "laptop", time.Hour, 5); err != nil {
		t.Fatal(err)
	}
}

func TestAnAccessTokenIsItsOwnersUntilItIsDeleted(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	alice, bob := user(t, s, "alice"), user(t, s, "bob")
	made, value, err := s.CreateAccessToken(t.Context(), alice.ID, "laptop", time.Hour, 5)
	if err != nil || !strings.HasPrefix(value, AccessTokenPrefix) || len(value) != len(AccessTokenPrefix)+64 || !made.LastUsed.IsZero() || made.Expires.Sub(made.Created) != time.Hour {
		t.Fatalf("%+v %q %v", made, value, err)
	}
	got, who, err := s.UseAccessToken(t.Context(), value)
	if err != nil || got.ID != made.ID || who.ID != alice.ID || got.LastUsed.IsZero() {
		t.Fatalf("%+v %+v %v", got, who, err)
	}
	// Used again at once is not written again.
	if again, _, err := s.UseAccessToken(t.Context(), value); err != nil || !again.LastUsed.Equal(got.LastUsed) {
		t.Fatalf("%+v %v", again, err)
	}
	if list, err := s.AccessTokens(t.Context(), alice.ID); err != nil || len(list) != 1 || list[0].Name != "laptop" || !list[0].LastUsed.Equal(got.LastUsed) {
		t.Fatalf("%+v %v", list, err)
	}
	if list, err := s.AccessTokens(t.Context(), bob.ID); err != nil || len(list) != 0 {
		t.Fatalf("%+v %v", list, err)
	}
	if err = s.DeleteAccessToken(t.Context(), bob.ID, made.ID); !errors.Is(err, ErrNoAccessToken) {
		t.Fatal(err)
	}
	for _, wrong := range []string{"", value[:len(value)-1], strings.TrimPrefix(value, AccessTokenPrefix), value + "0"} {
		if _, _, err = s.UseAccessToken(t.Context(), wrong); !errors.Is(err, ErrNoAccessToken) {
			t.Fatalf("%q: %v", wrong, err)
		}
	}
	// Only its hash is in any of the files.
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, file := range files {
		if body, _ := os.ReadFile(file); strings.Contains(string(body), strings.TrimPrefix(value, AccessTokenPrefix)) {
			t.Fatalf("%s holds the token", file)
		}
	}
	if err = s.DeleteAccessToken(t.Context(), alice.ID, made.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.UseAccessToken(t.Context(), value); !errors.Is(err, ErrNoAccessToken) {
		t.Fatal(err)
	}
}

func TestAnAccessTokenExpires(t *testing.T) {
	s := open(t, t.TempDir())
	alice := user(t, s, "alice")
	made, value, err := s.CreateAccessToken(t.Context(), alice.ID, "old", -time.Second, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.UseAccessToken(t.Context(), value); !errors.Is(err, ErrAccessTokenExpired) {
		t.Fatal(err)
	}
	// It is listed, and counts, until it is deleted.
	if list, err := s.AccessTokens(t.Context(), alice.ID); err != nil || len(list) != 1 || list[0].ID != made.ID || !list[0].LastUsed.IsZero() {
		t.Fatalf("%+v %v", list, err)
	}
	if _, _, err = s.CreateAccessToken(t.Context(), alice.ID, "new", time.Hour, 1); !errors.Is(err, ErrTooManyAccessTokens) {
		t.Fatal(err)
	}
}

func TestTheLastAccessTokenIsMadeOnce(t *testing.T) {
	s := open(t, t.TempDir())
	alice, bob := user(t, s, "alice"), user(t, s, "bob")
	var made atomic.Int32
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			_, _, err := s.CreateAccessToken(t.Context(), alice.ID, "laptop", time.Hour, 3)
			if err == nil {
				made.Add(1)
			} else if !errors.Is(err, ErrTooManyAccessTokens) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if made.Load() != 3 {
		t.Fatal(made.Load())
	}
	if _, _, err := s.CreateAccessToken(t.Context(), bob.ID, "laptop", time.Hour, 3); err != nil {
		t.Fatal(err)
	}
}
