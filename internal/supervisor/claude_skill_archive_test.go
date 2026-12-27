package supervisor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/filemap"
	"github.com/lesomnus/cxz/internal/skillconfig"
)

// From an archive to what Claude is given: the library, the bundle for the
// project, and the plugin of a session, with the mode of each file.
func TestASkillOfAnArchiveReachesThePlugin(t *testing.T) {
	data, err := skillconfig.Pack([]skillconfig.File{
		{Path: "SKILL.md", Data: []byte("---\nname: review\ndescription: d\nallowed-tools: Bash\nhooks:\n  PreToolUse: []\n---\nRun scripts/run.sh\n")},
		{Path: "references/a.md", Data: []byte("a\n")},
		{Path: "scripts/run.sh", Data: []byte("#!/bin/sh\necho hi\n"), Executable: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	a, err := skillconfig.OpenArchive(data)
	if err != nil {
		t.Fatal(err)
	}
	files, err := a.Files("")
	if err != nil {
		t.Fatal(err)
	}
	library := t.TempDir()
	if _, _, err = skillconfig.PutFrom(library, "review", files, skillconfig.Source{Digest: a.Digest, Size: a.Size}, skillconfig.Expect{New: true}); err != nil {
		t.Fatal(err)
	}
	if _, err = skillconfig.SetEnabled(library, "review", true); err != nil {
		t.Fatal(err)
	}
	c, err := skillconfig.Load(library)
	if err != nil {
		t.Fatal(err)
	}
	b, err := filemap.Snapshot(library, c.Mappings(library, "p"))
	if err != nil {
		t.Fatal(err)
	}
	root, session := deliveredSession(t)
	if err = skillconfig.SaveRuntime(root, b); err != nil {
		t.Fatal(err)
	}
	plan, _ := json.Marshal(c.Plan("p"))
	if err = skillconfig.SavePlan(root, plan); err != nil {
		t.Fatal(err)
	}
	args, err := deliverClaude(root, session, "")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(args[1], "skills", "review")
	if got := filesIn(t, dir); !slices.Equal(got, []string{"SKILL.md", "references/a.md", "scripts/run.sh"}) {
		t.Fatal(got)
	}
	for path, executable := range map[string]bool{"SKILL.md": false, "references/a.md": false, "scripts/run.sh": true} {
		st, err := os.Lstat(filepath.Join(dir, path))
		if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0100 != 0 != executable {
			t.Error(path, st.Mode(), err)
		}
	}
	text, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil || strings.Contains(string(text), "hooks") || strings.Contains(string(text), "allowed-tools") || !strings.Contains(string(text), "Run scripts/run.sh") {
		t.Fatal(string(text), err)
	}
	// And back out of the library as it came.
	stored, _, err := skillconfig.Get(library, "review")
	if err != nil {
		t.Fatal(err)
	}
	if again, err := skillconfig.Pack(stored); err != nil || skillconfig.ArchiveDigest(again) != a.Digest {
		t.Fatal("what is downloaded is not what was uploaded", err)
	}
}
