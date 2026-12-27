package accounts

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

const claudeFixture = "sk-ant-oat01-fixture_only-0123456789abcdefghijklmnopqrstuvwxyz"

func saveClaude(t *testing.T, root, account, token string) string {
	t.Helper()
	var out bytes.Buffer
	if err := CentralLogin(t.Context(), "claude", LoginRequest{Root: root, Account: account, Input: strings.NewReader(token + "\n"), Output: &out}); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestClaudeTokenIsSavedAndNeverShown(t *testing.T) {
	root := t.TempDir()
	state, err := CentralStatus(root, "claude", "work")
	if err != nil || state.State != "login_required" || !state.CanLogin || state.CanLogout || !state.Added.IsZero() {
		t.Fatal(state, err)
	}
	if out := saveClaude(t, root, "work", claudeFixture); strings.Contains(out, claudeFixture) || !strings.Contains(out, "claude setup-token") {
		t.Fatal(out)
	}
	state, err = CentralStatus(root, "claude", "work")
	if err != nil || state.State != "ready" || !state.CanLogin || !state.CanLogout || time.Since(state.Added) > time.Minute || strings.Contains(state.Message, claudeFixture[:12]) {
		t.Fatal(state, err)
	}
	if token, err := CentralToken(root, "claude", "work"); err != nil || token.AccessToken != claudeFixture {
		t.Fatal("not saved", err)
	}
	found := 0
	if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && info.Mode().Perm() != 0700 {
				t.Error(path, info.Mode())
			}
			return nil
		}
		b, _ := os.ReadFile(path)
		if bytes.Contains(b, []byte(claudeFixture)) {
			found++
			if info.Mode().Perm() != 0600 {
				t.Error(path, info.Mode())
			}
		}
		return nil
	}); err != nil || found != 1 {
		t.Fatal(found, err)
	}

	// Replacing it keeps what projects were given.
	grant, err := IssueGrant(root, "claude", "project", "work")
	if err != nil {
		t.Fatal(err)
	}
	second := strings.Replace(claudeFixture, "fixture", "another", 1)
	saveClaude(t, root, "work", second)
	if again, err := IssueGrant(root, "claude", "project", "work"); err != nil || again != grant {
		t.Fatal("the grant changed with the token", err)
	}
	if err := CentralLogout(t.Context(), root, "work"); err != nil {
		t.Fatal(err)
	}
	if _, err := CentralToken(root, "claude", "work"); err == nil {
		t.Fatal("still there after logout")
	}
	if _, err := os.Stat(capabilityPath(root, grant.Capability)); !os.IsNotExist(err) {
		t.Fatal("the grant survived logout", err)
	}
}

func TestWhatIsPlainlyNotAClaudeTokenIsRefused(t *testing.T) {
	root := t.TempDir()
	for name, input := range map[string]string{
		"nothing":        "",
		"canceled":       claudeFixture + "\x03",
		"an API key":     "sk-ant-api03-" + strings.Repeat("x", 60) + "\n",
		"an assignment":  ClaudeTokenVariable + "=" + claudeFixture + "\n",
		"part of one":    claudeFixture[:20] + "\n",
		"another script": claudeFixture + "é\n",
		"a novel":        strings.Repeat("x", 9000) + "\n",
	} {
		var out bytes.Buffer
		err := CentralLogin(t.Context(), "claude", LoginRequest{Root: root, Account: "work", Input: strings.NewReader(input), Output: &out})
		if err == nil {
			t.Error("accepted", name)
			continue
		}
		if said := err.Error() + out.String(); strings.Contains(said, claudeFixture[:20]) || strings.Contains(said, "xxxxxxxx") {
			t.Error(name, "was repeated:", said)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "central")); !os.IsNotExist(err) {
		t.Fatal("something was saved", err)
	}
}

// A terminal that wrapped the token puts line breaks in what is copied from it.
func TestAWrappedClaudeTokenIsPutTogether(t *testing.T) {
	root := t.TempDir()
	saveClaude(t, root, "work", claudeFixture[:30]+"\r\n  "+claudeFixture[30:]+"  ")
	if token, err := CentralToken(root, "claude", "work"); err != nil || token.AccessToken != claudeFixture {
		t.Fatal("not put together", err)
	}
}

func TestAPastedClaudeTokenIsNotEchoed(t *testing.T) {
	master, terminal, err := pty.Open()
	if err != nil {
		t.Skip(err)
	}
	defer master.Close()
	defer terminal.Close()
	root := t.TempDir()
	done := make(chan error, 1)
	go func() {
		done <- CentralLogin(t.Context(), "claude", LoginRequest{Root: root, Account: "work", Input: terminal, Output: terminal})
	}()
	var shown strings.Builder
	b := make([]byte, 4096)
	for !strings.Contains(shown.String(), "press Enter") {
		n, err := master.Read(b)
		if err != nil {
			t.Fatal(err)
		}
		shown.Write(b[:n])
	}
	time.Sleep(200 * time.Millisecond)
	io.WriteString(master, claudeFixture+"\r")
	for !strings.Contains(shown.String(), "Token saved") {
		n, err := master.Read(b)
		if err != nil {
			t.Fatal(err)
		}
		shown.Write(b[:n])
	}
	if err := <-done; err != nil || strings.Contains(shown.String(), claudeFixture[:12]) {
		t.Fatal(err, shown.String())
	}
}

func TestAnAbandonedClaudeLoginSavesNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	in, out := io.Pipe()
	defer out.Close()
	done := make(chan error, 1)
	go func() {
		done <- CentralLogin(ctx, "claude", LoginRequest{Root: t.TempDir(), Account: "work", Input: in, Output: io.Discard})
	}()
	io.WriteString(out, claudeFixture)
	cancel()
	if err := <-done; err == nil {
		t.Fatal("half a login was saved")
	}
}

func TestClaudeTokenReachesOnlyWhomItIsAddedFor(t *testing.T) {
	before := []string{"PATH=/bin", ClaudeTokenVariable + "=outer"}
	base := Environment(before, t.TempDir(), "work", "claude")
	kept := slices.Clone(base)
	got := ClaudeEnvironment(base, Token{AccessToken: claudeFixture})
	if !slices.Contains(got, ClaudeTokenVariable+"="+claudeFixture) || !slices.Equal(base, kept) || strings.Contains(strings.Join(base, "\n"), ClaudeTokenVariable) {
		t.Fatal(got, base)
	}
	if again := ClaudeEnvironment(before, Token{AccessToken: claudeFixture}); slices.Contains(again, ClaudeTokenVariable+"=outer") {
		t.Fatal("two tokens")
	}
}

func TestClaudeAndCodexGrantsAreNotEachOthers(t *testing.T) {
	root, project := t.TempDir(), t.TempDir()
	saveClaude(t, root, "work", claudeFixture)
	broker, err := StartBrokerTCP(root, "127.0.0.1:0", func(context.Context, string) error { t.Error("refreshed"); return nil })
	if err != nil {
		t.Fatal(err)
	}
	broker.Close()
	grant, err := IssueGrant(root, "claude", "project", "work")
	if err != nil {
		t.Fatal(err)
	}
	if err := InstallGrant(project, grant); err != nil {
		t.Fatal(err)
	}
	if err := (brokered{Claude}).Check(project, "work"); err != nil {
		t.Fatal(err)
	}
	if err := (brokered{Codex}).Check(project, "work"); err == nil {
		t.Fatal("Codex took the grant of Claude")
	}
	if auth, err := (brokered{Claude}).Launch(project, "work", []string{ClaudeTokenVariable + "=x"}); err != nil || strings.Contains(strings.Join(auth.Env, " "), ClaudeTokenVariable) || len(auth.Args) != 0 {
		t.Fatal(auth, err)
	}
}
