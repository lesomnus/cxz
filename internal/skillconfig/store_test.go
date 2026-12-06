package skillconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/filemap"
)

func files(name, description string, extra ...File) []File {
	return append([]File{{Path: "SKILL.md", Data: []byte(skill(name, description))}}, extra...)
}

// A skill goes in and comes back whole, through the library the manager owns,
// with an identity that says whether two copies are the same.
func TestPutStoresAndGetReadsBack(t *testing.T) {
	root := t.TempDir()
	in := files("review", "Review a diff.",
		File{Path: "scripts/run.sh", Data: []byte("#!/bin/sh\necho hi\n"), Executable: true},
		File{Path: "references/style.md", Data: []byte("Be kind.")})
	l, err := Put(root, "", "review", in)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Entries) != 1 || l.Entries[0].Effective || l.Entries[0].Digest != Digest(in) {
		t.Fatalf("a new skill should be stored, off, with its digest: %+v", l.Entries)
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
	if _, err := os.Stat(filepath.Join(Library(root), "review", "scripts", "run.sh")); err != nil {
		t.Fatal("not stored in the manager's library:", err)
	}

	// Replacing is whole: a file the new version does not have is gone, and
	// where the skill is switched on is kept.
	if _, err := SetDefault(root, "review", true); err != nil {
		t.Fatal(err)
	}
	next := files("review", "Review a diff, again.")
	l, err = Put(root, "", "review", next)
	if err != nil {
		t.Fatal(err)
	}
	if !l.Entries[0].Effective || l.Entries[0].Description != "Review a diff, again." {
		t.Fatalf("replacing lost the activation or kept the old description: %+v", l.Entries[0])
	}
	if out, _, _ := Get(root, "review"); len(out) != 1 {
		t.Fatalf("replacing left old files: %+v", out)
	}

	if _, err := Remove(root, "", "review"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(Library(root), "review")); !os.IsNotExist(err) {
		t.Fatal("removing a skill left its files")
	}
	if _, _, err := Get(root, "review"); err == nil {
		t.Fatal("read a removed skill")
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
		"twice":        files("x", "d", File{Path: "SKILL.md", Data: []byte("x")}),
		"file and dir": files("x", "d", File{Path: "a", Data: []byte("x")}, File{Path: "a/b", Data: []byte("x")}),
		"too big":      files("x", "d", File{Path: "big", Data: make([]byte, MaxBytes)}),
	} {
		if _, err := Put(root, "", "x", in); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := os.Stat(filepath.Join(Library(root), "x")); !os.IsNotExist(err) {
		t.Fatal("a refused put left files behind")
	}
}

// The narrowest decision wins: a session's own over its project's, its
// project's over the installation's default.
func TestASessionDecidesWithinItsProject(t *testing.T) {
	root := t.TempDir()
	for _, n := range []string{"review", "deploy"} {
		if _, err := Put(root, "", n, files(n, "d")); err != nil {
			t.Fatal(err)
		}
	}
	must := func(_ Listing, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(SetDefault(root, "review", true))
	must(SetProject(root, "alpha", "deploy", true))
	must(SetSession(root, "alpha", "s1", "review", false))
	must(SetSession(root, "beta", "s2", "deploy", true))

	c, _ := Load(root)
	for scope, want := range map[Scope]string{
		{}:                                "review",
		{Project: "alpha"}:                "deploy,review",
		{Project: "alpha", Session: "s1"}: "deploy",
		{Project: "alpha", Session: "s9"}: "deploy,review",
		{Project: "beta", Session: "s2"}:  "deploy,review",
		{Session: "s1"}:                   "deploy",
	} {
		if got := strings.Join(c.Resolve(c.scope(scope)), ","); got != want {
			t.Errorf("%+v resolved to %q, want %q", scope, got, want)
		}
	}
	// The view says whose decision each answer is.
	for _, e := range c.View(Scope{Session: "s1"}).Entries {
		if e.Name == "review" && (e.SessionOverride == nil || *e.SessionOverride || e.Effective) {
			t.Fatal("s1's own decision is not reported as its own")
		}
		if e.Name == "deploy" && (e.Override == nil || e.SessionOverride != nil || !e.Effective) {
			t.Fatal("s1 should inherit alpha's decision on deploy")
		}
	}

	// A project's delivery carries what any of its sessions may see, and the
	// plan says who gets what.
	plan := c.Plan("beta")
	if strings.Join(plan.Default, ",") != "review" || strings.Join(plan.For("s2"), ",") != "deploy,review" || strings.Join(plan.For("other"), ",") != "review" {
		t.Fatalf("beta's plan: %+v", plan)
	}
	var carried []string
	for _, m := range c.Mappings(root, "beta") {
		carried = append(carried, filepath.Base(m.Src))
	}
	if strings.Join(carried, ",") != "deploy,review" {
		t.Fatalf("beta's delivery carries %v; s2 turned deploy on", carried)
	}

	must(ClearSession(root, "s1", "review"))
	c, _ = Load(root)
	if _, ok := c.Sessions["s1"]; ok {
		t.Fatal("a session with no decisions left is still recorded")
	}
	if got := strings.Join(c.Resolve(c.scope(Scope{Project: "alpha", Session: "s1"})), ","); got != "deploy,review" {
		t.Fatalf("clearing s1 did not hand it back to alpha: %q", got)
	}
	if err := ForgetProject(root, "beta"); err != nil {
		t.Fatal(err)
	}
	c, _ = Load(root)
	if _, ok := c.Sessions["s2"]; ok {
		t.Fatal("forgetting a project kept its sessions' decisions")
	}
}

// One project runtime holds one delivery; each session lays out only its own
// share of it, and a session that lost a skill loses it from its directory.
func TestEachSessionGetsItsOwnShare(t *testing.T) {
	root := t.TempDir()
	runtime := t.TempDir()
	for _, n := range []string{"review", "deploy"} {
		if _, err := Put(root, "", n, files(n, "d")); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := SetDefault(root, "review", true); err != nil {
		t.Fatal(err)
	}
	if _, err := SetSession(root, "alpha", "s1", "deploy", true); err != nil {
		t.Fatal(err)
	}
	deliver := func() {
		t.Helper()
		c, _ := Load(root)
		b, err := filemap.Snapshot(root, c.Mappings(root, "alpha"))
		if err != nil {
			t.Fatal(err)
		}
		plan, _ := json.Marshal(c.Plan("alpha"))
		if err := SaveRuntime(runtime, b); err != nil {
			t.Fatal(err)
		}
		if err := SavePlan(runtime, plan); err != nil {
			t.Fatal(err)
		}
	}
	has := func(config, name string) bool {
		_, err := os.Stat(filepath.Join(config, "skills", name, "SKILL.md"))
		return err == nil
	}
	deliver()
	s1, s2 := filepath.Join(t.TempDir(), "s1"), filepath.Join(t.TempDir(), "s2")
	for id, config := range map[string]string{"s1": s1, "s2": s2} {
		if err := ApplyRuntime(runtime, id, "claude", config, t.TempDir(), t.TempDir()); err != nil {
			t.Fatal(err)
		}
	}
	if !has(s1, "review") || !has(s1, "deploy") || !has(s2, "review") || has(s2, "deploy") {
		t.Fatal("a session got another session's skill, or not its own")
	}

	if _, err := SetSession(root, "alpha", "s1", "deploy", false); err != nil {
		t.Fatal(err)
	}
	deliver()
	if err := ApplyRuntime(runtime, "s1", "claude", s1, t.TempDir(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if has(s1, "deploy") {
		t.Fatal("a session kept a skill it turned off")
	}

	// A manager that sends no plan leaves every delivered skill to everyone.
	if err := SavePlan(runtime, nil); err != nil {
		t.Fatal(err)
	}
	if err := ApplyRuntime(runtime, "s2", "claude", s2, t.TempDir(), t.TempDir()); err != nil {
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
	write(t, root, "review", skill("review", "Review a diff."))
	// Registered the old way: an index entry, files only in the share dir.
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
	if c.Skills["review"].Digest != digest || !c.Skills["review"].Enabled {
		t.Fatalf("migration lost the activation or the digest: %+v", c.Skills["review"])
	}
	// Twice is once.
	if failed, err := MigrateLegacy(root); err != nil || len(failed) != 0 {
		t.Fatal(failed, err)
	}
}
