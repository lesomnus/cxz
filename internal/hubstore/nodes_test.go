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

	"github.com/google/uuid"
)

func user(t *testing.T, s *Store, subject string) User {
	t.Helper()
	u, err := s.SignIn(t.Context(), SignIn{Issuer: "https://idp.example", Subject: subject})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// earlierUser is somebody a build before the last migration signed in.
func earlierUser(t *testing.T, s *Store, subject string) User {
	t.Helper()
	id, now := uuid.New(), time.Now().UTC()
	if _, err := s.db.Exec(`INSERT INTO users (id, issuer, subject, email, date_created, date_last_seen) VALUES (?,?,?,?,?,?)`,
		id.String(), "https://idp.example", subject, subject+"@example.com", now, now); err != nil {
		t.Fatal(err)
	}
	return User{ID: id}
}

func TestAPhaseOneStoreGainsNodes(t *testing.T) {
	dir := t.TempDir()
	all := migrations
	t.Cleanup(func() { migrations = all })
	migrations = all[:1]
	s := open(t, dir)
	alice := earlierUser(t, s, "alice")
	if _, _, _, err := s.CreateNode(t.Context(), alice.ID, "box"); err == nil {
		t.Fatal("the released schema already has nodes")
	}
	s.Close()
	migrations = all
	s = open(t, dir)
	if got, err := s.User(t.Context(), alice.ID); err != nil || got.Subject != "alice" {
		t.Fatal(got, err)
	}
	if _, _, _, err := s.CreateNode(t.Context(), alice.ID, "box"); err != nil {
		t.Fatal(err)
	}
}

func TestANodeJoinsWithATokenOnce(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	alice, bob := user(t, s, "alice"), user(t, s, "bob")
	node, token, expires, err := s.CreateNode(t.Context(), alice.ID, "box")
	if err != nil {
		t.Fatal(err)
	}
	if node.ID.Version() != 7 || node.Owner != alice.ID || node.Name != "box" || !node.Joined.IsZero() || !node.LastAttached.IsZero() || len(token) != 64 {
		t.Fatalf("%+v %q", node, token)
	}
	if left := time.Until(expires); left > JoinTokenLifetime || left < JoinTokenLifetime-time.Minute {
		t.Fatal(left)
	}
	if _, _, _, err = s.CreateNode(t.Context(), alice.ID, "box"); err == nil {
		t.Fatal("one owner has two nodes of one name")
	}
	if _, _, _, err = s.CreateNode(t.Context(), bob.ID, "box"); err != nil {
		t.Fatal("another owner cannot use the name:", err)
	}
	if _, _, _, err = s.CreateNode(t.Context(), uuid.New(), "box"); err == nil {
		t.Fatal("a node belongs to nobody")
	}

	for range 2 { // asking whose a token is leaves it as it is
		if got, err := s.NodeByJoinToken(t.Context(), token); err != nil || got.ID != node.ID || !got.Joined.IsZero() {
			t.Fatalf("%+v %v", got, err)
		}
	}
	joined, credential, err := s.Redeem(t.Context(), token)
	if err != nil || joined.ID != node.ID || joined.Joined.IsZero() || len(credential) != 64 || credential == token {
		t.Fatalf("%+v %v", joined, err)
	}
	for _, bad := range []string{token, credential, "", "x"} {
		if _, _, err = s.Redeem(t.Context(), bad); !errors.Is(err, ErrJoinRefused) {
			t.Fatalf("redeemed %q: %v", bad, err)
		}
		if _, err = s.NodeByJoinToken(t.Context(), bad); !errors.Is(err, ErrJoinRefused) {
			t.Fatalf("%q could be redeemed: %v", bad, err)
		}
	}
	if got, err := s.NodeByCredential(t.Context(), credential); err != nil || got.ID != node.ID {
		t.Fatal(got, err)
	}
	for _, bad := range []string{token, ""} {
		if _, err = s.NodeByCredential(t.Context(), bad); !errors.Is(err, ErrNoNode) {
			t.Fatalf("%q is a credential: %v", bad, err)
		}
	}
	if err = s.Attached(t.Context(), node.ID, credential); err != nil {
		t.Fatal(err)
	}
	nodes, err := s.Nodes(t.Context())
	if err != nil || len(nodes) != 2 || nodes[0].ID != node.ID || nodes[0].LastAttached.IsZero() || !nodes[1].LastAttached.IsZero() {
		t.Fatalf("%+v %v", nodes, err)
	}
	// Neither secret is at rest, in the store or in what SQLite keeps beside it.
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, path := range files {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(body), token) || strings.Contains(string(body), credential) {
			t.Fatalf("%s holds a secret", path)
		}
	}

	// Joining again replaces the credential, and only then.
	again, _, err := s.IssueJoinToken(t.Context(), node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.NodeByCredential(t.Context(), credential); err != nil {
		t.Fatal("a token that is not redeemed yet took the credential away:", err)
	}
	if _, _, err = s.Redeem(t.Context(), again); err != nil {
		t.Fatal(err)
	}
	if err = s.Attached(t.Context(), node.ID, credential); !errors.Is(err, ErrNoNode) {
		t.Fatal("the replaced credential attaches:", err)
	}
}

func TestARenamedNodeIsTheSameNode(t *testing.T) {
	s := open(t, t.TempDir())
	alice, bob := user(t, s, "alice"), user(t, s, "bob")
	node, token, _, err := s.CreateNode(t.Context(), alice.ID, "box")
	if err != nil {
		t.Fatal(err)
	}
	for owner, name := range map[uuid.UUID]string{alice.ID: "other", bob.ID: "laptop"} {
		if _, _, _, err = s.CreateNode(t.Context(), owner, name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = s.RenameNode(t.Context(), node.ID, "other"); err == nil || errors.Is(err, ErrNoNode) {
		t.Fatal("one owner has two nodes of one name:", err)
	}
	renamed, err := s.RenameNode(t.Context(), node.ID, "laptop")
	if err != nil || renamed.ID != node.ID || renamed.Owner != alice.ID || renamed.Name != "laptop" || !renamed.Created.Equal(node.Created) {
		t.Fatalf("%+v %v", renamed, err)
	}
	// What it was given before is still good.
	joined, credential, err := s.Redeem(t.Context(), token)
	if err != nil || joined.Name != "laptop" {
		t.Fatalf("%+v %v", joined, err)
	}
	if _, err = s.RenameNode(t.Context(), node.ID, "box"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.NodeByCredential(t.Context(), credential); err != nil || got.Name != "box" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err = s.RenameNode(t.Context(), uuid.New(), "x"); !errors.Is(err, ErrNoNode) {
		t.Fatal(err)
	}
}

func TestAJoinTokenEnds(t *testing.T) {
	s := open(t, t.TempDir())
	alice := user(t, s, "alice")
	node, first, _, err := s.CreateNode(t.Context(), alice.ID, "box")
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := s.IssueJoinToken(t.Context(), node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Redeem(t.Context(), first); !errors.Is(err, ErrJoinRefused) {
		t.Fatal("a token outlived the one after it:", err)
	}
	if _, err = s.db.Exec(`UPDATE join_tokens SET date_expires=?`, time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Redeem(t.Context(), second); !errors.Is(err, ErrJoinRefused) {
		t.Fatal("an expired token was redeemed:", err)
	}
	if _, err = s.NodeByJoinToken(t.Context(), second); !errors.Is(err, ErrJoinRefused) {
		t.Fatal("an expired token could be redeemed:", err)
	}

	third, _, err := s.IssueJoinToken(t.Context(), node.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteNode(t.Context(), node.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Redeem(t.Context(), third); !errors.Is(err, ErrJoinRefused) {
		t.Fatal("a removed node joined:", err)
	}
	var tokens int
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM join_tokens`).Scan(&tokens); err != nil || tokens != 0 {
		t.Fatal(tokens, err)
	}
	if err = s.DeleteNode(t.Context(), node.ID); !errors.Is(err, ErrNoNode) {
		t.Fatal(err)
	}
	if _, _, err = s.IssueJoinToken(t.Context(), node.ID); !errors.Is(err, ErrNoNode) {
		t.Fatal(err)
	}
}

// Two stores on one file, so that what decides is the database and not the one
// connection a store happens to have.
func TestOneOfManyRedeemsTheToken(t *testing.T) {
	dir := t.TempDir()
	stores := []*Store{open(t, dir), open(t, dir)}
	alice := user(t, stores[0], "alice")
	_, token, _, err := stores[0].CreateNode(t.Context(), alice.ID, "box")
	if err != nil {
		t.Fatal(err)
	}
	var won atomic.Int32
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			switch _, credential, err := stores[i%2].Redeem(t.Context(), token); {
			case err == nil:
				won.Add(1)
				if _, err = stores[0].NodeByCredential(t.Context(), credential); err != nil {
					t.Error("the credential that was given out is not the node's:", err)
				}
			case !errors.Is(err, ErrJoinRefused):
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if won.Load() != 1 {
		t.Fatalf("%d redeemed one token", won.Load())
	}
}
