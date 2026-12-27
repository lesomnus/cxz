package hubstore

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestANodeHasOneOpenUpdate(t *testing.T) {
	s := open(t, t.TempDir())
	alice, err := s.SignIn(t.Context(), SignIn{Issuer: "https://idp.example", Subject: "1"})
	if err != nil {
		t.Fatal(err)
	}
	var nodes []uuid.UUID
	for _, name := range []string{"one", "two"} {
		n, _, _, err := s.CreateNode(t.Context(), alice.ID, name)
		if err != nil {
			t.Fatal(err)
		}
		nodes = append(nodes, n.ID)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	request := func(node uuid.UUID, at int) NodeUpdate {
		return NodeUpdate{ID: uuid.New(), Node: node, Requester: alice.ID, Installation: "i", Target: "latest", State: "pending", Position: at, Created: now.Add(time.Duration(at) * time.Second), Expires: now.Add(time.Hour)}
	}
	first := request(nodes[0], 0)
	if err = s.AddUpdates(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	// All of a sequence or none of it.
	if err = s.AddUpdates(t.Context(), request(nodes[1], 0), request(nodes[0], 1)); !errors.Is(err, ErrUpdateOpen) {
		t.Fatal(err)
	}
	if all, err := s.OpenUpdates(t.Context()); err != nil || len(all) != 1 || all[0].ID != first.ID || !all[0].Expires.Equal(first.Expires) || !all[0].Delivered.IsZero() {
		t.Fatalf("%+v %v", all, err)
	}
	if err = s.AddUpdates(t.Context(), request(uuid.New(), 0)); !errors.Is(err, ErrNoNode) {
		t.Fatal(err)
	}
	refused := errors.New("no")
	if _, err = s.ChangeUpdate(t.Context(), first.ID, func(v *NodeUpdate) error { v.State = "x"; return refused }); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	done, err := s.ChangeUpdate(t.Context(), first.ID, func(v *NodeUpdate) error {
		v.State, v.From, v.To, v.Finished, v.CancelledBy = "succeeded", "a", "b", now, alice.ID
		return nil
	})
	if err != nil || done.State != "succeeded" {
		t.Fatalf("%+v %v", done, err)
	}
	if got, err := s.Update(t.Context(), first.ID); err != nil || got.To != "b" || got.CancelledBy != alice.ID || got.Finished.IsZero() {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err = s.ChangeUpdate(t.Context(), first.ID, func(*NodeUpdate) error { return nil }); !errors.Is(err, ErrNoUpdate) {
		t.Fatal("a finished one changes:", err)
	}
	if _, err = s.OpenUpdate(t.Context(), nodes[0]); !errors.Is(err, ErrNoUpdate) {
		t.Fatal(err)
	}
	// A new one can be asked for, and only so many old ones are kept.
	for i := range updatesKept + 5 {
		v := request(nodes[0], i+1)
		if err = s.AddUpdates(t.Context(), v); err != nil {
			t.Fatal(err)
		}
		if _, err = s.ChangeUpdate(t.Context(), v.ID, func(v *NodeUpdate) error { v.Finished = now; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	var kept int
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM node_updates`).Scan(&kept); err != nil || kept > updatesKept+1 {
		t.Fatal(kept, err)
	}

	if err = s.PutNodeVersion(t.Context(), NodeVersion{Node: nodes[0], Status: []byte("{}"), Seen: now}); err != nil {
		t.Fatal(err)
	}
	if err = s.PutNodeVersion(t.Context(), NodeVersion{Node: uuid.New(), Status: []byte("{}"), Seen: now}); !errors.Is(err, ErrNoNode) {
		t.Fatal(err)
	}
	if v, err := s.NodeVersions(t.Context()); err != nil || string(v[nodes[0]].Status) != "{}" {
		t.Fatalf("%+v %v", v, err)
	}
	// Nothing of a node outlives it.
	if err = s.DeleteNode(t.Context(), nodes[0]); err != nil {
		t.Fatal(err)
	}
	last, err := s.LastUpdates(t.Context())
	versions, verr := s.NodeVersions(t.Context())
	if err != nil || verr != nil || len(last) != 0 || len(versions) != 0 {
		t.Fatalf("%+v %+v %v %v", last, versions, err, verr)
	}
}
