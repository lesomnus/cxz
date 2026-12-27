package skillconfig

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A skill goes in and comes back whole, through the library the manager owns,
// with an identity that says whether two copies are the same.
func TestPutStoresAndGetReadsBack(t *testing.T) {
	root := t.TempDir()
	in := files("review", "Review a diff.",
		File{Path: "scripts/run.sh", Data: []byte("#!/bin/sh\necho hi\n"), Executable: true},
		File{Path: "references/style.md", Data: []byte("Be kind.")})
	s, created, err := Put(root, "review", in)
	if err != nil {
		t.Fatal(err)
	}
	if !created || s.ID == "" || s.Enabled || s.Digest != Digest(in) || s.Description != "Review a diff." {
		t.Fatalf("a new skill should be stored, off, with its id and digest: %+v", s)
	}
	out, digest, err := Get(root, "review")
	if err != nil {
		t.Fatal(err)
	}
	if digest != Digest(in) || len(out) != 3 {
		t.Fatalf("read back %d files, digest %s", len(out), digest)
	}
	for _, f := range out {
		if f.Path == "scripts/run.sh" && !f.Executable {
			t.Fatal("the executable bit was lost")
		}
	}

	// Its owner's alone, and a script its owner can run, as docs/security.md says.
	for name, want := range map[string]os.FileMode{"SKILL.md": 0600, "scripts/run.sh": 0700} {
		info, err := os.Stat(filepath.Join(Library(root), "review", name))
		if err != nil || info.Mode().Perm() != want {
			t.Fatal(name, info, err)
		}
	}
	if out, err := exec.Command(filepath.Join(Library(root), "review", "scripts", "run.sh")).Output(); err != nil || string(out) != "hi\n" {
		t.Fatal("a script does not run for its owner", string(out), err)
	}

	// Replacing is whole: a file the new version does not have is gone, and
	// the record -- its id, where it is switched on -- is kept.
	must[Skill](t)(SetEnabled(root, "review", true))
	next, created, err := Put(root, "review", files("review", "Review a diff, again."))
	if err != nil {
		t.Fatal(err)
	}
	if created || next.ID != s.ID || !next.Enabled || next.Description != "Review a diff, again." {
		t.Fatalf("replacing lost the record or the activation: %+v", next)
	}
	if out, _, _ := Get(root, "review"); len(out) != 1 {
		t.Fatalf("replacing left old files: %+v", out)
	}
}

func TestPutRefusesWhatCannotBeStoredOrDelivered(t *testing.T) {
	root := t.TempDir()
	for name, in := range map[string][]File{
		"escapes":      files("x", "d", File{Path: "../evil", Data: []byte("x")}),
		"absolute":     files("x", "d", File{Path: "/etc/passwd", Data: []byte("x")}),
		"unclean":      files("x", "d", File{Path: "a/./b", Data: []byte("x")}),
		"no SKILL.md":  {{Path: "README.md", Data: []byte("x")}},
		"wrong name":   files("other", "d"),
		"no desc":      {{Path: "SKILL.md", Data: []byte("---\nname: x\n---\n")}},
		"twice":        files("x", "d", File{Path: "SKILL.md", Data: []byte("x")}),
		"file and dir": files("x", "d", File{Path: "a", Data: []byte("x")}, File{Path: "a/b", Data: []byte("x")}),
		"too big":      files("x", "d", File{Path: "big", Data: make([]byte, MaxBytes)}),
	} {
		if _, _, err := Put(root, "x", in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := os.Stat(filepath.Join(Library(root), "x")); !os.IsNotExist(err) {
		t.Fatal("a refused put left files behind")
	}
}

// One project runtime holds one delivery; each session lays out only its own
// share of it, and a session that lost a skill loses it from its directory.
func TestEachSessionGetsItsOwnShare(t *testing.T) {
	root := t.TempDir()
	runtime := t.TempDir()
	put(t, root, "review", "deploy")
	must[Skill](t)(SetEnabled(root, "review", true))
	must[Activation](t)(Activate(root, "deploy", Scope{Project: "alpha", Session: "s1"}, true))
	deliver := func() {
		t.Helper()
		deliverTo(t, root, runtime, "alpha")
	}
	has := func(config, name string) bool {
		_, err := os.Stat(filepath.Join(config, "skills", name, "SKILL.md"))
		return err == nil
	}
	deliver()
	s1, s2 := filepath.Join(t.TempDir(), "s1"), filepath.Join(t.TempDir(), "s2")
	for id, config := range map[string]string{"s1": s1, "s2": s2} {
		if _, err := ApplyRuntime(runtime, id, config); err != nil {
			t.Fatal(err)
		}
	}
	if !has(s1, "review") || !has(s1, "deploy") || !has(s2, "review") || has(s2, "deploy") {
		t.Fatal("a session got another session's skill, or not its own")
	}
	must[Activation](t)(Activate(root, "deploy", Scope{Project: "alpha", Session: "s1"}, false))
	deliver()
	if _, err := ApplyRuntime(runtime, "s1", s1); err != nil {
		t.Fatal(err)
	}
	if has(s1, "deploy") {
		t.Fatal("a session kept a skill it turned off")
	}
	// A manager that sends no plan leaves every delivered skill to everyone.
	if err := SavePlan(runtime, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyRuntime(runtime, "s2", s2); err != nil {
		t.Fatal(err)
	}
	if !has(s2, "review") {
		t.Fatal("without a plan, the delivery was not laid out")
	}
}

// Skills registered when the library was the share directory are brought into
// the manager's own library once, and delivery reads only that.
func TestRegisteredLegacySkillsAreBroughtIn(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(LegacyLibrary(root), "review")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(skill("review", "Review a diff.")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := save(root, Config{Skills: map[string]Skill{"review": {Description: "Review a diff.", Enabled: true}}}); err != nil {
		t.Fatal(err)
	}
	failed, err := MigrateLegacy(root)
	if err != nil || len(failed) != 0 {
		t.Fatal(failed, err)
	}
	out, digest, err := Get(root, "review")
	if err != nil || len(out) != 1 {
		t.Fatal(out, err)
	}
	c, _ := Load(root)
	if c.Skills["review"].Digest != digest || !c.Skills["review"].Enabled || c.Skills["review"].ID == "" {
		t.Fatalf("migration lost the activation, the digest or the id: %+v", c.Skills["review"])
	}
	if failed, err := MigrateLegacy(root); err != nil || len(failed) != 0 {
		t.Fatal(failed, err)
	}
	if strings.Contains(digest, " ") {
		t.Fatal(digest)
	}
}

// deliverTo brings a runtime what a library has for a project, as a Manager
// does, and answers how many skills it sent.
func deliverTo(t *testing.T, library, runtime, project string) (sent int) {
	t.Helper()
	offer, left, err := OfferFor(library, project)
	if err != nil || len(left) > 0 {
		t.Fatal(left, err)
	}
	missing, err := Accept(runtime, offer)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range offer.Skills {
		if !slices.Contains(missing, v.Digest) {
			continue
		}
		files, err := Offering(library, v)
		if err != nil {
			t.Fatal(err)
		}
		digest, err := store(runtime, files)
		if err != nil || digest != v.Digest {
			t.Fatal(digest, err)
		}
		sent++
	}
	if missing, err = Accept(runtime, offer); err != nil || len(missing) > 0 {
		t.Fatal("still missing after a delivery:", missing, err)
	}
	return sent
}
