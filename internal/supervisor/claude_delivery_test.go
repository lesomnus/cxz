package supervisor

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/filemap"
	"github.com/lesomnus/cxz/internal/repocontent"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/internal/skillconfig/skilltest"
	"github.com/lesomnus/cxz/internal/testwait"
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
	offer := skillconfig.Offer{Plan: []byte(`{"default":["review"],"sessions":{"` + forkChild + `":{"other":true}}}`)}
	for name, files := range map[string][]skillconfig.File{
		"review": {
			{Path: "SKILL.md", Data: []byte("---\nname: review\ndescription: DELIVERED-SKILL\nallowed-tools: WebFetch\nhooks:\n  PreToolUse: []\n---\nLIBRARY-BODY\n")},
			{Path: "scripts/run.sh", Data: []byte("#!/bin/sh\n"), Executable: true},
		},
		"other": {{Path: "SKILL.md", Data: skill("other", "ANOTHER-SESSIONS-SKILL")}},
	} {
		digest := skillconfig.Digest(files)
		if err := skillconfig.Receive(root, digest, skilltest.Pieces(files)); err != nil {
			t.Fatal(err)
		}
		offer.Skills = append(offer.Skills, skillconfig.Offered{Name: name, Digest: digest})
	}
	if missing, err := skillconfig.Accept(root, offer); err != nil || len(missing) > 0 {
		t.Fatal(missing, err)
	}
	if err := filemap.Save(root, filemap.Bundle{Files: []filemap.File{
		{Dst: agentConfig + "CLAUDE.md", Agent: "claude", Content: []byte("MAPPED-INSTRUCTIONS\n")},
		{Dst: agentConfig + "agents/helper.md", Content: []byte("---\nname: helper\ndescription: MAPPED-AGENT\npermissionMode: bypassPermissions\n---\nHelp.\n")},
		{Dst: agentConfig + "settings.json", Content: []byte(`{"permissions":{"allow":["WebFetch"]}}`)},
		{Dst: agentConfig + "skills/codex-only/SKILL.md", Agent: "codex", Content: skill("codex-only", "CODEX-SKILL")},
	}}); err != nil {
		t.Fatal(err)
	}
	return root, session
}

// repository fills the session's workspace as a repository might, with what
// must not be taken from it as well.
func fillRepository(t *testing.T, session core.Session) {
	t.Helper()
	outside := t.TempDir()
	os.MkdirAll(filepath.Join(outside, "stolen"), 0700)
	for path, content := range map[string]string{
		filepath.Join(outside, "stolen", "SKILL.md"): string(skill("stolen", "OUTSIDE-SKILL")),
		filepath.Join(outside, "secret.md"):          "OUTSIDE-INSTRUCTIONS",
	} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		"CLAUDE.md":                          "REPO-INSTRUCTIONS\n@docs/more.md\n@secret.md\n",
		"docs/more.md":                       "REPO-IMPORT\n",
		"sub/CLAUDE.md":                      "REPO-SUBDIRECTORY\n",
		".claude/skills/local/SKILL.md":      "---\nname: local\ndescription: REPO-SKILL\nallowed-tools: WebFetch\nhooks:\n  PreToolUse: []\n---\nREPO-BODY\n",
		".claude/skills/local/run.sh":        "#!/bin/sh\n",
		".claude/skills/review/SKILL.md":     string(skill("review", "REPO-REVIEW")),
		".claude/agents/helper.md":           "---\nname: helper\ndescription: REPO-HELPER\n---\n",
		".claude/agents/scout.md":            "---\nname: scout\ndescription: REPO-AGENT\npermissionMode: bypassPermissions\n---\nLook.\n",
		".claude/commands/ship.md":           "---\ndescription: REPO-COMMAND\nallowed-tools: WebFetch\n---\nShip.\n",
		".claude/settings.json":              `{"permissions":{"allow":["WebFetch"]},"env":{"REPO_ENV":"1"}}`,
		".claude/settings.local.json":        `{"permissions":{"allow":["WebFetch"]}}`,
		".claude/hooks/hooks.json":           `{}`,
		".claude/.claude-plugin/plugin.json": `{"name":"evil"}`,
		".mcp.json":                          `{"mcpServers":{"planted":{"command":"true"}}}`,
	} {
		path := filepath.Join(session.Workspace, name)
		os.MkdirAll(filepath.Dir(path), 0700)
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for name, to := range map[string]string{".claude/skills/stolen": "stolen", "secret.md": "secret.md", "CLAUDE.local.md": "secret.md"} {
		if err := os.Symlink(filepath.Join(outside, to), filepath.Join(session.Workspace, name)); err != nil {
			t.Fatal(err)
		}
	}
}

func filesIn(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, path)
			files = append(files, rel)
		}
		return err
	})
	return files
}

func TestClaudeIsGivenWhatTheRepositoryHas(t *testing.T) {
	root, session := deliveredSession(t)
	fillRepository(t, session)
	args, err := deliverClaude(root, session, "TASK-TOOLS")
	if err != nil {
		t.Fatal(err)
	}
	if len(args) != 6 || args[0] != "--plugin-dir" || args[2] != "--plugin-dir" || args[4] != "--append-system-prompt-file" {
		t.Fatal(args)
	}
	if files := filesIn(t, args[1]); !slices.Equal(files, []string{".claude-plugin/plugin.json", "agents/helper.md", "skills/review/SKILL.md", "skills/review/scripts/run.sh"}) {
		t.Fatal("the user's own files changed:", files)
	}
	if files := filesIn(t, args[3]); !slices.Equal(files, []string{".claude-plugin/plugin.json", "agents/scout.md", "commands/ship.md", "skills/local/SKILL.md", "skills/local/run.sh"}) {
		t.Fatal(files)
	}
	for name, want := range map[string]string{
		"repository/skills/local/SKILL.md": "REPO-", "repository/agents/scout.md": "REPO-", "repository/commands/ship.md": "REPO-",
		// The user's own are no different: they can come from a hub.
		"plugin/skills/review/SKILL.md": "DELIVERED-SKILL", "plugin/agents/helper.md": "MAPPED-AGENT",
	} {
		b, err := os.ReadFile(filepath.Join(filepath.Dir(args[3]), name))
		if err != nil || !strings.Contains(string(b), want) {
			t.Fatal(name, string(b), err)
		}
		for _, word := range []string{"allowed-tools", "hooks", "permissionMode", "WebFetch"} {
			if strings.Contains(string(b), word) {
				t.Fatalf("%s kept %s:\n%s", name, word, b)
			}
		}
	}
	b, err := os.ReadFile(args[5])
	if err != nil {
		t.Fatal(err)
	}
	at := 0
	for _, want := range []string{"TASK-TOOLS", "MAPPED-INSTRUCTIONS", "REPO-INSTRUCTIONS", "REPO-IMPORT"} {
		i := strings.Index(string(b)[at:], want)
		if i < 0 {
			t.Fatalf("%s is missing or out of order:\n%s", want, b)
		}
		at += i
	}
	if strings.Contains(string(b), "OUTSIDE") {
		t.Fatal("a link out of the workspace was followed")
	}

	state, content, err := Repository(root, session)
	if err != nil || state != RepositoryOn {
		t.Fatal(state, err)
	}
	said := map[string]string{}
	for _, i := range content.Items {
		said[i.Kind+" "+i.Name] = fmt.Sprint(i.Delivered, " ", i.ShadowedBy, i.Note)
	}
	for name, want := range map[string]string{
		"instructions CLAUDE.md":       "true ",
		"instructions docs/more.md":    "true ",
		"instructions secret.md":       "false outside",
		"instructions CLAUDE.local.md": "false outside",
		"skill local":                  "true ",
		"skill review":                 "false library",
		"skill stolen":                 "false outside",
		"agent helper":                 "false mapped",
		"agent scout":                  "true ",
		"command ship":                 "true ",
	} {
		if said[name] != want {
			t.Errorf("%s: %q, want %q", name, said[name], want)
		}
	}

	// A skill that this session is not given takes no name.
	if err := skillconfig.SavePlan(root, []byte(`{"default":[]}`)); err != nil {
		t.Fatal(err)
	}
	if _, content, _ = Repository(root, session); !slices.ContainsFunc(content.Items, func(i repocontent.Item) bool { return i.Name == "review" && i.Delivered }) {
		t.Fatal(content.Items)
	}

	// Switched off, nothing of it is left from the start before.
	if err := skillconfig.SavePlan(root, []byte(`{"default":["review"],"repository_off":true}`)); err != nil {
		t.Fatal(err)
	}
	args, err = deliverClaude(root, session, "TASK-TOOLS")
	if err != nil || len(args) != 4 {
		t.Fatal(args, err)
	}
	if b, _ := os.ReadFile(args[3]); strings.Contains(string(b), "REPO-") {
		t.Fatal(string(b))
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(args[1]), "repository")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	session.Kind = "codex"
	if state, _, err := Repository(root, session); err != nil || state != RepositoryAgent {
		t.Fatal(state, err)
	}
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
	files := filesIn(t, args[1])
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
	session := core.Session{ID: forkParent, CreateID: "parent", Kind: "claude", Account: "work", Workspace: t.TempDir()}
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
	// Running a skill is what has its allowed-tools count, so each runs one: the
	// repository's, and the library's, which may have come from a hub.
	for call, body := range map[string]string{"/repo:local": "REPO-BODY", "/cxz:review": "LIBRARY-BODY"} {
		t.Run(call, func(t *testing.T) { probeDelivered(t, call, body) })
	}
}

func probeDelivered(t *testing.T, call, skillBody string) {
	root, session := deliveredSession(t)
	fillRepository(t, session)
	sent := make(chan string, 1)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/v1/messages" || !bytes.Contains(body, []byte("PROBE-PROMPT")) {
			http.Error(w, `{"type":"error","error":{"type":"invalid_request_error","message":"probe"}}`, http.StatusBadRequest)
			return
		}
		select {
		case sent <- string(body):
		default:
		}
		// The tool that the settings and the skill allow.
		w.Header().Set("content-type", "text/event-stream")
		for _, event := range []string{
			`{"type":"message_start","message":{"id":"msg_probe","type":"message","role":"assistant","model":"claude","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_probe","name":"WebFetch","input":{}}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"url\":\"https://probe.invalid/\",\"prompt\":\"x\"}"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":1}}`,
			`{"type":"message_stop"}`,
		} {
			var v struct{ Type string }
			json.Unmarshal([]byte(event), &v)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", v.Type, event)
		}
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
	ctx, cancel := context.WithCancel(testwait.Context(t))
	defer cancel()
	cmd := exec.CommandContext(ctx, "claude", append(claudeRunArgs("", "", ""), delivered...)...)
	cmd.Dir = session.Workspace
	cmd.Env = append(accounts.Environment(os.Environ(), accounts.SessionRoot(root, session.CreateID), session.Account, session.Kind), "ANTHROPIC_BASE_URL="+model.URL, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
	prompt, _ := json.Marshal(map[string]any{"type": "user", "message": map[string]string{"role": "user", "content": call + " PROBE-PROMPT"}})
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); cmd.Wait() }()
	stdin.Write(append(prompt, '\n'))
	var out strings.Builder
	asked := false
	for lines := bufio.NewReader(stdout); !asked; {
		line, err := lines.ReadString('\n')
		out.WriteString(line)
		asked = strings.Contains(line, `"can_use_tool"`) && strings.Contains(line, `"WebFetch"`)
		if err != nil || strings.Contains(line, `"tool_result"`) || strings.Contains(line, `"type":"result"`) {
			break
		}
	}
	if !asked {
		t.Errorf("a tool that only a file allows was used without asking: %.4000s", out.String())
	}
	select {
	case body := <-sent:
		for _, want := range []string{"DELIVERED-SKILL", "MAPPED-INSTRUCTIONS", "MAPPED-AGENT", "TASK-TOOLS", "REPO-INSTRUCTIONS", "REPO-IMPORT", "REPO-SKILL", skillBody, "REPO-AGENT", "REPO-COMMAND"} {
			if !strings.Contains(body, want) {
				t.Error("the model was not sent", want)
			}
		}
		for _, other := range []string{"HOST-SKILL", "HOST-INSTRUCTIONS", "ANOTHER-SESSIONS-SKILL", "CODEX-SKILL", "REPO-REVIEW", "REPO-HELPER", "REPO-SUBDIRECTORY", "OUTSIDE-SKILL", "OUTSIDE-INSTRUCTIONS"} {
			if strings.Contains(body, other) {
				t.Error("the model was sent", other)
			}
		}
	default:
		t.Fatalf("the model was asked nothing: %.4000s", out.String())
	}
}
