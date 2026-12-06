package skillconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/filemap"
)

func skill(name, description string) string {
	return "---\nname: " + name + "\ndescription: " + description + "\n---\n\nDo the thing.\n"
}

func files(name, description string, extra ...File) []File {
	return append([]File{{Path: "SKILL.md", Data: []byte(skill(name, description))}}, extra...)
}

func put(t *testing.T, root string, names ...string) {
	t.Helper()
	for _, n := range names {
		if _, _, err := Put(root, n, files(n, "d")); err != nil {
			t.Fatal(err)
		}
	}
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

// One library, and each project decides what of it it sees. A skill nobody
// enabled reaches nobody, which is also what keeps the delivered bundle small.
func TestAProjectSeesOnlyWhatItEnabled(t *testing.T) {
	root := t.TempDir()
	put(t, root, "review", "deploy")
	c, _ := Load(root)
	if got := c.Resolve(Scope{Project: "alpha"}); len(got) != 0 {
		t.Fatal("a new skill reached a project on its own:", got)
	}
	must[Skill](t)(SetEnabled(root, "review", true))
	must[Activation](t)(Activate(root, "review", Scope{Project: "beta"}, false))
	must[Activation](t)(Activate(root, "deploy", Scope{Project: "alpha"}, true))
	c, _ = Load(root)
	for project, want := range map[string]string{"alpha": "deploy,review", "beta": "", "gamma": "review"} {
		if got := strings.Join(c.Resolve(Scope{Project: project}), ","); got != want {
			t.Fatalf("%s resolved to %q, want %q", project, got, want)
		}
	}
	// The view separates a project's own decision from what it inherits.
	for _, e := range c.View(Scope{Project: "beta"}).Entries {
		switch e.Name {
		case "review":
			if e.Override == nil || *e.Override || e.Effective {
				t.Fatal("beta's opt-out is not reported as its own decision")
			}
		case "deploy":
			if e.Override != nil || e.Effective {
				t.Fatal("beta should be inheriting deploy, switched off")
			}
		}
	}
	// Erasing the decision is inheriting again.
	must[Activation](t)(EraseActivation(root, "", "review", Scope{Project: "beta"}))
	c, _ = Load(root)
	if got := strings.Join(c.Resolve(Scope{Project: "beta"}), ","); got != "review" {
		t.Fatalf("erasing beta's decision did not restore the default: %q", got)
	}
}

// A decision is one record per scope and skill: deciding again changes it
// rather than adding another, and it keeps its id.
func TestADecisionIsOneRecord(t *testing.T) {
	root := t.TempDir()
	put(t, root, "review")
	a := must[Activation](t)(Activate(root, "review", Scope{Project: "alpha"}, true))
	b := must[Activation](t)(Activate(root, "review", Scope{Project: "alpha"}, false))
	if a.ID == "" || a.ID != b.ID || b.Enabled {
		t.Fatalf("deciding again made another record or did not change it: %+v %+v", a, b)
	}
	if c := must[Activation](t)(SetActivation(root, a.ID, true)); !c.Enabled {
		t.Fatal("changing a decision by its id did not change it")
	}
	_, activations, _ := Records(root)
	if len(activations) != 1 {
		t.Fatal(activations)
	}
	if _, err := Activate(root, "nope", Scope{Project: "alpha"}, true); err == nil {
		t.Fatal("decided about a skill the library does not have")
	}
	if _, err := Activate(root, "review", Scope{}, true); err == nil {
		t.Fatal("decided without a project")
	}
	if _, err := EraseActivation(root, "missing", "", Scope{}); err == nil {
		t.Fatal("erased a decision that does not exist")
	}
}

// The narrowest decision wins: a session's own over its project's, its
// project's over the installation's default.
func TestASessionDecidesWithinItsProject(t *testing.T) {
	root := t.TempDir()
	put(t, root, "review", "deploy")
	must[Skill](t)(SetEnabled(root, "review", true))
	must[Activation](t)(Activate(root, "deploy", Scope{Project: "alpha"}, true))
	must[Activation](t)(Activate(root, "review", Scope{Project: "alpha", Session: "s1"}, false))
	must[Activation](t)(Activate(root, "deploy", Scope{Project: "beta", Session: "s2"}, true))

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
	for _, e := range c.View(Scope{Session: "s1"}).Entries {
		if e.Name == "review" && (e.SessionOverride == nil || *e.SessionOverride || e.Effective) {
			t.Fatal("s1's own decision is not reported as its own")
		}
		if e.Name == "deploy" && (e.Override == nil || e.SessionOverride != nil || !e.Effective) {
			t.Fatal("s1 should inherit alpha's decision on deploy")
		}
	}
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

	if err := ForgetSession(root, "s1"); err != nil {
		t.Fatal(err)
	}
	if err := ForgetProject(root, "beta"); err != nil {
		t.Fatal(err)
	}
	_, activations, _ := Records(root)
	if len(activations) != 1 || activations[0].Project != "alpha" || activations[0].Session != "" {
		t.Fatalf("forgetting left %+v", activations)
	}
}

// Erasing a skill takes its decisions and its files with it.
func TestErasingASkillTakesEverythingAboutIt(t *testing.T) {
	root := t.TempDir()
	put(t, root, "review", "deploy")
	must[Activation](t)(Activate(root, "review", Scope{Project: "alpha"}, true))
	must[Activation](t)(Activate(root, "deploy", Scope{Project: "alpha"}, true))
	must[Skill](t)(Erase(root, "review"))
	skills, activations, _ := Records(root)
	if _, ok := skills["review"]; ok || len(activations) != 1 || activations[0].Skill != "deploy" {
		t.Fatalf("erasing review left %v %+v", skills, activations)
	}
	if _, err := os.Stat(filepath.Join(Library(root), "review")); !os.IsNotExist(err) {
		t.Fatal("erasing a skill left its files")
	}
	if _, err := Erase(root, "review"); err == nil {
		t.Fatal("erased a skill twice")
	}
}

// Turning a skill off has to take it away again, or a project keeps what it
// was once shown. cxz owns this directory; the provider's own skills live
// under a dot-prefixed name and are not ours to remove.
func TestDisablingRemovesWhatWasDelivered(t *testing.T) {
	root := t.TempDir()
	runtime := t.TempDir()
	config := filepath.Join(t.TempDir(), "config")
	put(t, root, "review")
	must[Skill](t)(SetEnabled(root, "review", true))
	deliver := func() {
		t.Helper()
		c, _ := Load(root)
		b, err := filemap.Snapshot(root, c.Mappings(root, "alpha"))
		if err != nil {
			t.Fatal(err)
		}
		if err := SaveRuntime(runtime, b); err != nil {
			t.Fatal(err)
		}
		if err := ApplyRuntime(runtime, "", "claude", config, t.TempDir(), t.TempDir()); err != nil {
			t.Fatal(err)
		}
	}
	system := filepath.Join(config, "skills", ".system", "imagegen")
	if err := os.MkdirAll(system, 0700); err != nil {
		t.Fatal(err)
	}
	deliver()
	if _, err := os.Stat(filepath.Join(config, "skills", "review", "SKILL.md")); err != nil {
		t.Fatal("skill was not delivered:", err)
	}
	must[Activation](t)(Activate(root, "review", Scope{Project: "alpha"}, false))
	deliver()
	if _, err := os.Stat(filepath.Join(config, "skills", "review")); !os.IsNotExist(err) {
		t.Fatal("a disabled skill stayed in the session")
	}
	if _, err := os.Stat(system); err != nil {
		t.Fatal("removed the provider's own skills:", err)
	}
}

func TestNamesFollowTheSpecification(t *testing.T) {
	if err := ValidateName(Reserved); err == nil {
		t.Fatal("took the name the provider installs into")
	}
	for _, bad := range []string{"Review", "-review", "review-", "re--view", ""} {
		if err := ValidateName(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

// Decisions kept as maps before they were records are read as records, and
// the old maps are not written back.
func TestDecisionsKeptAsMapsBecomeRecords(t *testing.T) {
	root := t.TempDir()
	if err := core.WriteJSON(filepath.Join(root, filename), map[string]any{
		"skills":   map[string]any{"review": map[string]any{"description": "Review.", "enabled": true}},
		"projects": map[string]any{"alpha": map[string]bool{"review": false}},
		"sessions": map[string]any{"s1": map[string]any{"project": "beta", "skills": map[string]bool{"review": false}}},
	}); err != nil {
		t.Fatal(err)
	}
	c, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if c.Skills["review"].ID == "" || len(c.Activations) != 2 {
		t.Fatalf("not converted: %+v", c)
	}
	if got := strings.Join(c.Resolve(Scope{Project: "alpha"}), ","); got != "" {
		t.Fatalf("alpha's decision was lost: %q", got)
	}
	if got := strings.Join(c.Resolve(Scope{Project: "beta", Session: "s1"}), ","); got != "" {
		t.Fatalf("s1's decision was lost: %q", got)
	}
	must[Skill](t)(SetEnabled(root, "review", true))
	b, _ := os.ReadFile(filepath.Join(root, filename))
	if strings.Contains(string(b), `"projects"`) || strings.Contains(string(b), `"sessions"`) {
		t.Fatal("the old maps were written back")
	}
}

// A read does not write.
func TestListingDoesNotCreateAConfig(t *testing.T) {
	root := t.TempDir()
	if _, err := List(root, Scope{Project: "alpha"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Records(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, filename)); !os.IsNotExist(err) {
		t.Fatal("reading wrote a configuration file")
	}
}
