package auxiliary

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
)

func TestHelperCatalogReusesDedicatedAccountCredentials(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	root := t.TempDir()
	bin := filepath.Join(t.TempDir(), "provider")
	// Only initialization is permitted: a model turn or login would fail.
	script := `#!/bin/sh
read -r request
case "$request" in
 *'"subtype":"initialize"'*) ;;
 *) exit 9;;
esac
printf '%s\n' '{"type":"control_response","response":{"request_id":"init","subtype":"success","response":{"models":[{"value":"fixture"}]}}}'
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	probe := func(alias, task string) (Output, error) {
		raw, _ := json.Marshal(HelperInput{Input: Input{Task: task, Profile: Profile{Account: alias, Agent: "claude", Backend: accounts.ProjectLocalOAuth}}, Binary: bin})
		var buf bytes.Buffer
		err := Serve(t.Context(), root, bytes.NewReader(raw), &buf)
		var out Output
		if err == nil {
			err = json.Unmarshal(buf.Bytes(), &out)
		}
		return out, err
	}
	if out, err := probe("work", "models"); err != nil || !out.NeedsLogin || len(out.Models) != 1 {
		t.Fatalf("missing auth: %+v %v", out, err)
	}
	if _, err := probe("work", "summary"); err == nil {
		t.Fatal("generation accepted missing auth")
	}
	if err := accounts.Install(root, "work", "claude", []byte(`{"claudeAiOauth":{"accessToken":"fixture-only"}}`)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if out, err := probe("work", "models"); err != nil || out.NeedsLogin || len(out.Models) != 1 {
			t.Fatalf("stored auth not reused: %+v %v", out, err)
		}
	}
	if out, err := probe("other", "models"); err != nil || !out.NeedsLogin {
		t.Fatalf("cross-account credential reuse: %+v %v", out, err)
	}
	lock, err := core.Lock(filepath.Join(accounts.Dir(root, "work"), "login.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if out, err := probe("work", "models"); err == nil || out.NeedsLogin {
		t.Fatalf("busy profile treated as missing login: %+v %v", out, err)
	}
}

// Which models there are is not a secret of an account. A fresh installation
// has nobody logged in and still has a default model to choose. See cxz#457.
func TestModelsAreListedWithoutALogin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	claude := `read -r request
[ "$ANTHROPIC_API_KEY" = "" ] || exit 8
case "$CLAUDE_CONFIG_DIR" in "$FIXTURE_ROOT"/*) exit 7;; esac
printf '%s\n' '{"type":"control_response","response":{"request_id":"init","subtype":"success","response":{"models":[{"value":"opus","displayName":"Opus"}]}}}'
`
	codex := `case "$CODEX_HOME" in "$FIXTURE_ROOT"/*) exit 7;; esac
read -r init; printf '%s\n' '{"id":"init","result":{}}'
read -r initialized; read -r list
case "$list" in *'"model/list"'*) ;; *) exit 9;; esac
printf '%s\n' '{"id":"models","result":{"data":[{"model":"gpt-test","displayName":"Test"}]}}'
`
	for name, tc := range map[string]struct {
		agent, backend, script, model string
	}{
		"claude":                  {"claude", accounts.ProjectLocalOAuth, claude, "opus"},
		"codex, session login":    {"codex", accounts.ProjectLocalOAuth, codex, "gpt-test"},
		"codex, account login":    {"codex", accounts.BrokeredAccessToken, codex, "gpt-test"},
		"an agent without a list": {"claude", accounts.ProjectLocalOAuth, "exit 1\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("FIXTURE_ROOT", root)
			t.Setenv("ANTHROPIC_API_KEY", "must-not-be-used")
			bin := filepath.Join(t.TempDir(), "provider")
			if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+tc.script), 0700); err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(HelperInput{Input: Input{Task: "models", Profile: Profile{Account: "work", Agent: tc.agent, Backend: tc.backend}}, Binary: bin})
			var buf bytes.Buffer
			if err := Serve(t.Context(), root, bytes.NewReader(raw), &buf); err != nil {
				t.Fatal(err)
			}
			var out Output
			if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			if !out.NeedsLogin {
				t.Fatal("the missing login was not reported")
			}
			if tc.model == "" && len(out.Models) != 0 || tc.model != "" && (len(out.Models) != 1 || out.Models[0].ID != tc.model) {
				t.Fatalf("%+v", out)
			}
		})
	}
}
