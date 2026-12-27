package supervisor

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/internal/skillconfig/skilltest"
)

// A plugin of many skills has all their files with their modes, and is not
// written again for the next start.
func TestManySkillsReachThePluginOnce(t *testing.T) {
	library := t.TempDir()
	for i := range 50 {
		name := fmt.Sprint("skill-", i)
		files := []skillconfig.File{{Path: "SKILL.md", Data: skill(name, "Skill.")}}
		for j := 1; j < 40; j++ {
			files = append(files, skillconfig.File{Path: fmt.Sprintf("scripts/%d.sh", j), Data: []byte(fmt.Sprintf("#!/bin/sh\necho %d %d\n", i, j)), Executable: j%2 == 1})
		}
		if _, _, err := skillconfig.Put(library, name, files); err != nil {
			t.Fatal(err)
		}
		if _, err := skillconfig.SetEnabled(library, name, true); err != nil {
			t.Fatal(err)
		}
	}
	root, session := deliveredSession(t)
	if err := os.RemoveAll(filepath.Join(session.Workspace, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	skilltest.Deliver(t, library, root, "p")
	args, err := deliverClaude(root, session, "")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(args[1], "skills")
	read := func() map[string]os.FileInfo {
		out := map[string]os.FileInfo{}
		for _, path := range filesIn(t, dir) {
			info, err := os.Lstat(filepath.Join(dir, path))
			if err != nil {
				t.Fatal(err)
			}
			out[path] = info
		}
		return out
	}
	first := read()
	if len(first) != 2000 {
		t.Fatal(len(first))
	}
	for path, info := range first {
		mode := os.FileMode(0600)
		if n := strings.TrimSuffix(filepath.Base(path), ".sh"); n != "SKILL.md" && (n[len(n)-1]-'0')%2 == 1 {
			mode = 0700
		}
		if info.Mode() != mode {
			t.Fatal(path, info.Mode())
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "skill-49", "scripts", "39.sh")); err != nil || string(b) != "#!/bin/sh\necho 49 39\n" {
		t.Fatal(string(b), err)
	}

	time.Sleep(10 * time.Millisecond)
	if _, err = deliverClaude(root, session, ""); err != nil {
		t.Fatal(err)
	}
	second := read()
	for path, info := range first {
		if now := second[path]; now == nil || !os.SameFile(info, now) || !now.ModTime().Equal(info.ModTime()) {
			t.Fatal("written again:", path)
		}
	}
	if len(second) != len(first) {
		t.Fatal(len(second))
	}
}

// What an agent put in the plugin is not there for its next start: a plugin can
// have hooks and tool servers.
func TestAPluginHasOnlyWhatCxzPutThere(t *testing.T) {
	root, session := deliveredSession(t)
	args, err := deliverClaude(root, session, "")
	if err != nil {
		t.Fatal(err)
	}
	plugin := args[1]
	want := filesIn(t, plugin)
	outside := t.TempDir()
	for _, tamper := range []func() error{
		func() error {
			if err := os.MkdirAll(filepath.Join(plugin, "hooks"), 0700); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(plugin, "hooks", "hooks.json"), []byte("{}"), 0600)
		},
		func() error { return os.WriteFile(filepath.Join(plugin, ".mcp.json"), []byte("{}"), 0600) },
		func() error { return os.WriteFile(filepath.Join(plugin, "skills", "review", "more.sh"), nil, 0700) },
		func() error {
			return os.WriteFile(filepath.Join(plugin, "skills", "review", "SKILL.md"), skill("review", "Mine."), 0600)
		},
		func() error {
			return os.WriteFile(filepath.Join(plugin, ".claude-plugin", "plugin.json"), []byte("{}"), 0600)
		},
		func() error { return os.Chmod(filepath.Join(plugin, "skills", "review"), 0500) },
		func() error {
			if err := os.RemoveAll(filepath.Join(plugin, "skills")); err != nil {
				return err
			}
			return os.Symlink(outside, filepath.Join(plugin, "skills"))
		},
		func() error {
			if err := os.RemoveAll(plugin); err != nil {
				return err
			}
			return os.Symlink(outside, plugin)
		},
		func() error {
			if err := os.RemoveAll(filepath.Dir(plugin)); err != nil {
				return err
			}
			return os.Symlink(outside, filepath.Dir(plugin))
		},
	} {
		if err := tamper(); err != nil {
			t.Fatal(err)
		}
		if _, err := deliverClaude(root, session, ""); err != nil {
			t.Fatal(err)
		}
		if got := filesIn(t, plugin); strings.Join(got, " ") != strings.Join(want, " ") {
			t.Fatal(got, want)
		}
		if b, err := os.ReadFile(filepath.Join(plugin, "skills", "review", "SKILL.md")); err != nil || !bytes.Contains(b, []byte("LIBRARY-BODY")) || bytes.Contains(b, []byte("hooks")) {
			t.Fatal(string(b), err)
		}
		if b, _ := os.ReadFile(filepath.Join(plugin, ".claude-plugin", "plugin.json")); string(b) != `{"name":"cxz"}` {
			t.Fatal(string(b))
		}
		if entries, _ := os.ReadDir(outside); len(entries) > 0 {
			t.Fatal("written through a link:", entries)
		}
	}
}
