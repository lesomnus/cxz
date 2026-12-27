package hubstore

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/lesomnus/cxz/internal/skillconfig"
)

func content(text string) []skillconfig.File {
	return []skillconfig.File{{Path: "SKILL.md", Data: []byte(text)}, {Path: "scripts/run", Data: []byte("#!/bin/sh"), Executable: true}, {Path: "empty"}}
}

func put(t *testing.T, s *Store, owner uuid.UUID, name, text string, enabled *bool) (Skill, bool) {
	t.Helper()
	v, created, err := s.PutSkill(t.Context(), owner, name, "about "+text, content(text), enabled)
	if err != nil {
		t.Fatal(err)
	}
	return v, created
}

func makeNode(t *testing.T, s *Store, owner uuid.UUID, name string) uuid.UUID {
	t.Helper()
	n, _, _, err := s.CreateNode(t.Context(), owner, name)
	if err != nil {
		t.Fatal(err)
	}
	return n.ID
}

func TestAPhaseTwoStoreGainsSkills(t *testing.T) {
	dir := t.TempDir()
	all := migrations
	t.Cleanup(func() { migrations = all })
	migrations = all[:2]
	s := open(t, dir)
	alice := earlierUser(t, s, "alice")
	node := makeNode(t, s, alice.ID, "box")
	s.Close()
	migrations = all
	s = open(t, dir)
	v, _ := put(t, s, alice.ID, "review", "one", nil)
	if _, err := s.RecordNodeSkill(t.Context(), NodeSkill{Node: node, Skill: v.ID, Status: SkillSynced, Revision: v.Revision}); err != nil {
		t.Fatal(err)
	}
}

func TestASkillIsKeptWholeAndPerOwner(t *testing.T) {
	s := open(t, t.TempDir())
	alice, bob := user(t, s, "alice"), user(t, s, "bob")
	on, off := true, false
	one, created := put(t, s, alice.ID, "review", "one", &on)
	if !created || one.Revision != 1 || !one.Enabled || one.Digest != skillconfig.Digest(content("one")) || !one.Erased.IsZero() {
		t.Fatalf("%+v %v", one, created)
	}
	if theirs, created := put(t, s, bob.ID, "review", "two", nil); !created || theirs.ID == one.ID || theirs.Enabled {
		t.Fatalf("%+v %v", theirs, created)
	}
	if same, created := put(t, s, alice.ID, "review", "one", nil); created || same != one {
		t.Fatalf("nothing changed and it did: %+v", same)
	}
	two, created := put(t, s, alice.ID, "review", "two", nil)
	if created || two.ID != one.ID || two.Revision != 2 || !two.Enabled || two.Digest == one.Digest {
		t.Fatalf("%+v %v", two, created)
	}
	got, files, err := s.SkillFiles(t.Context(), one.ID)
	if err != nil || got != two || skillconfig.Digest(files) != two.Digest || len(files) != 3 {
		t.Fatalf("%+v %v %v", got, files, err)
	}
	if v, err := s.EnableSkill(t.Context(), alice.ID, "review", true); err != nil || v != two {
		t.Fatalf("%+v %v", v, err)
	}
	if v, err := s.EnableSkill(t.Context(), alice.ID, "review", off); err != nil || v.Enabled || v.Revision != 3 {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := s.EnableSkill(t.Context(), alice.ID, "other", true); !errors.Is(err, ErrNoSkill) {
		t.Fatal(err)
	}
	if err := s.EraseSkill(t.Context(), alice.ID, "review"); err != nil {
		t.Fatal(err)
	}
	if all, err := s.Skills(t.Context(), alice.ID); err != nil || len(all) != 0 {
		t.Fatalf("remembered though no node has it: %+v %v", all, err)
	}
	if err := s.EraseSkill(t.Context(), alice.ID, "review"); !errors.Is(err, ErrNoSkill) {
		t.Fatal(err)
	}
	if all, err := s.Skills(t.Context(), bob.ID); err != nil || len(all) != 1 {
		t.Fatalf("%+v %v", all, err)
	}
}

func TestSkillsAreLimitedPerOwner(t *testing.T) {
	s := open(t, t.TempDir())
	alice, bob := user(t, s, "alice"), user(t, s, "bob")
	big := []skillconfig.File{{Path: "SKILL.md", Data: make([]byte, skillconfig.MaxBytes)}}
	for i := range MaxSkillBytes / skillconfig.MaxBytes {
		if _, _, err := s.PutSkill(t.Context(), alice.ID, fmt.Sprintf("s%d", i), "d", big, nil); err != nil {
			t.Fatal(i, err)
		}
	}
	if _, _, err := s.PutSkill(t.Context(), alice.ID, "more", "d", content("x"), nil); !errors.Is(err, ErrSkillLimit) || !strings.Contains(err.Error(), "19 files and 268435466 bytes") || !strings.Contains(err.Error(), "at most 20000 files and 256 MiB") {
		t.Fatal(err)
	}
	// Replacing one makes room of its own.
	put(t, s, alice.ID, "s0", "small", nil)
	put(t, s, alice.ID, "more", "x", nil)
	for i := range MaxSkills {
		put(t, s, bob.ID, fmt.Sprintf("s%d", i), "x", nil)
	}
	if _, _, err := s.PutSkill(t.Context(), bob.ID, "more", "d", content("x"), nil); !errors.Is(err, ErrSkillLimit) || !strings.Contains(err.Error(), "256 skills") {
		t.Fatal(err)
	}
	put(t, s, bob.ID, "s0", "y", nil)
}

// What a pass over a node found is not recorded over what happened meanwhile.
func TestARecordOfANodesSkillIsNotWrittenOverAnother(t *testing.T) {
	s := open(t, t.TempDir())
	alice, bob := user(t, s, "alice"), user(t, s, "bob")
	node, theirs := makeNode(t, s, alice.ID, "box"), makeNode(t, s, bob.ID, "box")
	v, _ := put(t, s, alice.ID, "review", "one", nil)
	first := NodeSkill{Node: node, Skill: v.ID, Status: SkillConflict, Revision: v.Revision, Held: "sha256:theirs"}
	st, err := s.RecordNodeSkill(t.Context(), first)
	if err != nil || st.Held != first.Held || st.Status != SkillConflict {
		t.Fatalf("%+v %v", st, err)
	}
	stale := func(name string, v NodeSkill) {
		t.Helper()
		if _, err := s.RecordNodeSkill(t.Context(), v); !errors.Is(err, ErrStale) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	stale("made twice", first)
	stale("another owner's node", NodeSkill{Node: theirs, Skill: v.ID, Status: SkillSynced, Revision: v.Revision})
	stale("a node that is gone", NodeSkill{Node: uuid.New(), Skill: v.ID, Status: SkillSynced, Revision: v.Revision})
	if err = s.DecideNodeSkill(t.Context(), alice.ID, node, "review", false); err != nil {
		t.Fatal(err)
	}
	stale("decided meanwhile", st)
	all, err := s.NodeSkills(t.Context(), alice.ID)
	if err != nil || len(all) != 1 || all[0].Status != SkillPending || all[0].Applied != "sha256:theirs" {
		t.Fatalf("%+v %v", all, err)
	}
	put(t, s, alice.ID, "review", "two", nil)
	stale("changed meanwhile", all[0])
	for name, got := range map[string]error{
		"nothing to decide":    s.DecideNodeSkill(t.Context(), alice.ID, node, "review", true),
		"somebody else's node": s.DecideNodeSkill(t.Context(), alice.ID, theirs, "review", true),
	} {
		if !errors.Is(got, ErrNoConflict) {
			t.Fatal(name, got)
		}
	}
	if err = s.DecideNodeSkill(t.Context(), bob.ID, node, "review", true); !errors.Is(err, ErrNoSkill) {
		t.Fatal(err)
	}
}

func TestARemovedSkillIsRememberedWhileANodeHoldsIt(t *testing.T) {
	s := open(t, t.TempDir())
	alice := user(t, s, "alice")
	held, kept, untouched, gone := makeNode(t, s, alice.ID, "held"), makeNode(t, s, alice.ID, "kept"), makeNode(t, s, alice.ID, "untouched"), makeNode(t, s, alice.ID, "gone")
	v, _ := put(t, s, alice.ID, "review", "one", nil)
	for _, st := range []NodeSkill{
		{Node: held, Status: SkillSynced, Applied: v.Digest},
		{Node: gone, Status: SkillSynced, Applied: v.Digest},
		{Node: kept, Status: SkillKept, Applied: v.Digest},
		{Node: untouched, Status: SkillConflict, Held: "x"},
	} {
		st.Skill, st.Revision = v.ID, v.Revision
		if _, err := s.RecordNodeSkill(t.Context(), st); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.EraseSkill(t.Context(), alice.ID, "review"); err != nil {
		t.Fatal(err)
	}
	remembered := func() ([]Skill, []NodeSkill) {
		t.Helper()
		skills, err := s.Skills(t.Context(), alice.ID)
		if err != nil {
			t.Fatal(err)
		}
		at, err := s.NodeSkills(t.Context(), alice.ID)
		if err != nil {
			t.Fatal(err)
		}
		return skills, at
	}
	skills, at := remembered()
	if len(skills) != 1 || skills[0].Erased.IsZero() || len(at) != 2 {
		t.Fatalf("%+v %+v", skills, at)
	}
	if _, _, err := s.SkillFiles(t.Context(), v.ID); !errors.Is(err, ErrNoSkill) {
		t.Fatal(err)
	}

	// Made again it is the same one, and what the nodes were given still known.
	again, created := put(t, s, alice.ID, "review", "two", nil)
	if !created || again.ID != v.ID || !again.Erased.IsZero() || again.Revision != 3 {
		t.Fatalf("%+v %v", again, created)
	}
	_, at = remembered()
	if len(at) != 2 || at[0].Applied != v.Digest {
		t.Fatalf("%+v", at)
	}
	if err := s.ForgetNodeSkill(t.Context(), at[0]); !errors.Is(err, ErrStale) {
		t.Fatal("forgot what is there:", err)
	}

	if err := s.EraseSkill(t.Context(), alice.ID, "review"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteNode(t.Context(), gone); err != nil {
		t.Fatal(err)
	}
	skills, at = remembered()
	if len(skills) != 1 || len(at) != 1 || at[0].Node != held {
		t.Fatalf("%+v %+v", skills, at)
	}
	if err := s.ForgetNodeSkill(t.Context(), at[0]); err != nil {
		t.Fatal(err)
	}
	if skills, at = remembered(); len(skills) != 0 || len(at) != 0 {
		t.Fatalf("%+v %+v", skills, at)
	}
}
