package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/filemap"
	"github.com/lesomnus/cxz/internal/skillconfig"
)

func skill(name, description string) []byte {
	return []byte("---\nname: " + name + "\ndescription: " + description + "\n---\nDo it.\n")
}

// deliveredSession is a session whose project was pushed two skills, one of
// them for another session only, and mappings of its own.
func deliveredSession(t *testing.T) (string, core.Session) {
	t.Helper()
	root := t.TempDir()
	session := core.Session{ID: forkParent, CreateID: "parent", Kind: "claude", Account: "work", AuthBackend: accounts.ProjectLocalOAuth, Workspace: t.TempDir()}
	profile := accounts.SessionRoot(root, session.CreateID)
	if err := accounts.Install(profile, session.Account, session.Kind, []byte(`{"claudeAiOauth":{"accessToken":"synthetic","refreshToken":"synthetic","expiresAt":4102444800000,"scopes":["user:inference","user:profile"],"subscriptionType":"max"}}`)); err != nil {
		t.Fatal(err)
	}
	if err := skillconfig.SaveRuntime(root, filemap.Bundle{Files: []filemap.File{
		{Dst: agentConfig + "skills/review/SKILL.md", Content: skill("review", "DELIVERED-SKILL")},
		{Dst: agentConfig + "skills/review/scripts/run.sh", Content: []byte("#!/bin/sh\n"), Executable: true},
		{Dst: agentConfig + "skills/other/SKILL.md", Content: skill("other", "ANOTHER-SESSIONS-SKILL")},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := skillconfig.SavePlan(root, []byte(`{"default":["review"],"sessions":{"`+forkChild+`":{"other":true}}}`)); err != nil {
		t.Fatal(err)
	}
	if err := filemap.Save(root, filemap.Bundle{Files: []filemap.File{
		{Dst: agentConfig + "CLAUDE.md", Agent: "claude", Content: []byte("MAPPED-INSTRUCTIONS\n")},
		{Dst: agentConfig + "agents/helper.md", Content: []byte("---\nname: helper\ndescription: MAPPED-AGENT\n---\nHelp.\n")},
		{Dst: agentConfig + "settings.json", Content: []byte(`{"permissions":{"allow":["WebFetch"]}}`)},
		{Dst: agentConfig + "skills/codex-only/SKILL.md", Agent: "codex", Content: skill("codex-only", "CODEX-SKILL")},
	}}); err != nil {
		t.Fatal(err)
	}
	return root, session
}

func TestClaudeIsGivenWhatIsDeliveredAndNoSettings(t *testing.T) {
	root, session := deliveredSession(t)
	// What an earlier run of the agent left where it can write.
	config := accounts.Config(accounts.SessionRoot(root, session.CreateID), session.Account)
	stale := filepath.Join(filepath.Dir(config), "delivery", "plugin", "hooks", "hooks.json")
	for path, content := range map[string]string{
		stale: `{}`,
		filepath.Join(config, "skills", "planted", "SKILL.md"): string(skill("planted", "PLANTED")),
		filepath.Join(config, "CLAUDE.md"):                     "PLANTED",
	} {
		os.MkdirAll(filepath.Dir(path), 0700)
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	args, err := deliverClaude(root, session, "TASK-TOOLS")
	if err != nil {
		t.Fatal(err)
	}
	if len(args) != 4 || args[0] != "--plugin-dir" || args[2] != "--append-system-prompt-file" {
		t.Fatal(args)
	}
	var files []string
	filepath.WalkDir(args[1], func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(args[1], path)
			files = append(files, rel)
		}
		return err
	})
	if !slices.Equal(files, []string{".claude-plugin/plugin.json", "agents/helper.md", "skills/review/SKILL.md", "skills/review/scripts/run.sh"}) {
		t.Fatal(files)
	}
	if st, err := os.Stat(filepath.Join(args[1], "skills/review/scripts/run.sh")); err != nil || st.Mode().Perm()&0100 == 0 {
		t.Fatal("a skill's script lost its executable bit", err)
	}
	text, err := os.ReadFile(args[3])
	if err != nil || !strings.HasPrefix(string(text), "TASK-TOOLS\n") || !strings.Contains(string(text), "MAPPED-INSTRUCTIONS") || strings.Contains(string(text), "PLANTED") {
		t.Fatal(string(text), err)
	}
	// Claude's own settings sources stay off, or what the agent writes in its
	// configuration directory could allow tools for its next run.
	if !slices.Contains(claudeRunArgs("", "", ""), "--setting-sources=") {
		t.Fatal("Claude loads settings from a directory the agent can write")
	}
}

func TestClaudeWithNothingDelivered(t *testing.T) {
	session := core.Session{ID: forkParent, CreateID: "parent", Kind: "claude", Account: "work"}
	if args, err := deliverClaude(t.TempDir(), session, ""); err != nil || len(args) != 0 {
		t.Fatal(args, err)
	}
	if args, err := deliverClaude(t.TempDir(), session, "TASK-TOOLS"); err != nil || !slices.Equal(args, []string{"--append-system-prompt", "TASK-TOOLS"}) {
		t.Fatal(args, err)
	}
}

// Opt-in capability probe: a real CLI against a Messages API that is this test,
// with a made-up credential. What the model is sent is the only proof that a
// delivered file reached it.
func TestInstalledClaudeReceivesWhatIsDelivered(t *testing.T) {
	if os.Getenv("CXZ_PROBE_CLAUDE") != "1" {
		t.Skip("set CXZ_PROBE_CLAUDE=1 for isolated CLI capability probe")
	}
	root, session := deliveredSession(t)
	sent := make(chan string, 1)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path == "/v1/messages" && bytes.Contains(body, []byte("PROBE-PROMPT")) {
			select {
			case sent <- string(body):
			default:
			}
		}
		http.Error(w, `{"type":"error","error":{"type":"invalid_request_error","message":"probe"}}`, http.StatusBadRequest)
	}))
	defer model.Close()

	// The host user's own Claude, in the environment cxz starts from.
	host := t.TempDir()
	hosted := filepath.Join(host, ".claude", "skills", "hosted")
	os.MkdirAll(hosted, 0700)
	os.WriteFile(filepath.Join(hosted, "SKILL.md"), skill("hosted", "HOST-SKILL"), 0600)
	os.WriteFile(filepath.Join(host, ".claude", "CLAUDE.md"), []byte("HOST-INSTRUCTIONS"), 0600)
	t.Setenv("HOME", host)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(host, ".claude"))

	delivered, err := deliverClaude(root, session, "TASK-TOOLS")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "claude", append(claudeRunArgs("", "", ""), delivered...)...)
	cmd.Dir = session.Workspace
	cmd.Env = append(accounts.Environment(os.Environ(), accounts.SessionRoot(root, session.CreateID), session.Account, session.Kind), "ANTHROPIC_BASE_URL="+model.URL, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
	prompt, _ := json.Marshal(map[string]any{"type": "user", "message": map[string]string{"role": "user", "content": "PROBE-PROMPT"}})
	cmd.Stdin = bytes.NewReader(append(prompt, '\n'))
	out, _ := cmd.CombinedOutput()
	select {
	case body := <-sent:
		for _, want := range []string{"DELIVERED-SKILL", "MAPPED-INSTRUCTIONS", "MAPPED-AGENT", "TASK-TOOLS"} {
			if !strings.Contains(body, want) {
				t.Error("the model was not sent", want)
			}
		}
		for _, other := range []string{"HOST-SKILL", "HOST-INSTRUCTIONS", "ANOTHER-SESSIONS-SKILL", "CODEX-SKILL"} {
			if strings.Contains(body, other) {
				t.Error("the model was sent", other)
			}
		}
	default:
		t.Fatalf("the model was asked nothing: %.2000s", out)
	}
}
