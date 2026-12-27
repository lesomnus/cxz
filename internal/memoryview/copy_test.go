package memoryview

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/memorywire"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func copyFixture(t *testing.T) (string, string, CopyQuery, string) {
	t.Helper()
	source, q, config := fixture(t, "claude")
	q.Session.ID = strings.Repeat("a", 24)
	put(t, config, "projects/old/memory/MEMORY.md", "remember the old project")
	put(t, config, "projects/old/memory/topic.md", "topic")
	targetRoot := t.TempDir()
	target := core.Session{ID: strings.Repeat("b", 24), CreateID: "target-id", Kind: "claude", Account: "other"}
	targetConfig := accounts.Config(accounts.SessionRoot(targetRoot, target.CreateID), target.Account)
	if err := os.MkdirAll(targetConfig, 0700); err != nil {
		t.Fatal(err)
	}
	put(t, targetRoot, filepath.Join("sessions", target.ID, "supervisor.lock"), "")
	put(t, targetRoot, filepath.Join("session-profiles", filepath.Base(accounts.SessionRoot(targetRoot, target.CreateID)), "accounts", target.Account, "login.lock"), "")
	return source, targetRoot, CopyQuery{Source: q.Session, Target: target, Path: "projects/old/memory", TargetPath: "projects/new/memory"}, targetConfig
}
func TestCopyMemoryAcrossAccountsWithoutOverwrite(t *testing.T) {
	source, target, q, config := copyFixture(t)
	put(t, config, ".credentials.json", "keep-target-login")
	message, err := Copy(t.Context(), source, target, q)
	if err != nil || !strings.Contains(message, "Copied 3 entries") {
		t.Fatal(message, err)
	}
	b, err := os.ReadFile(filepath.Join(config, "projects/new/memory/MEMORY.md"))
	if err != nil || string(b) != "remember the old project" {
		t.Fatal(string(b), err)
	}
	if _, err = Copy(t.Context(), source, target, q); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatal("overwrote destination", err)
	}
	b, err = os.ReadFile(filepath.Join(config, ".credentials.json"))
	if err != nil || string(b) != "keep-target-login" {
		t.Fatal("changed target login", err)
	}
	matches, _ := filepath.Glob(filepath.Join(config, "projects/new/.cxz-memory-*"))
	if len(matches) != 0 {
		t.Fatal("staging leaked", matches)
	}
}
func TestCopyRejectsActiveTargetTraversalAndSymlinks(t *testing.T) {
	source, target, q, config := copyFixture(t)
	lock, err := core.Lock(filepath.Join(core.Dir(target, q.Target.ID), "supervisor.lock"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Copy(t.Context(), source, target, q); err == nil || !strings.Contains(err.Error(), "stop the target") {
		t.Fatal("copied into running agent", err)
	}
	lock.Close()
	for _, dest := range []string{"../outside", "auth.json", "projects/../auth.json", "projects/new/.credentials.json"} {
		bad := q
		bad.TargetPath = dest
		if _, err = Copy(t.Context(), source, target, bad); err == nil {
			t.Fatal("accepted", dest)
		}
	}
	if err = os.Symlink(t.TempDir(), filepath.Join(config, "projects")); err != nil {
		t.Fatal(err)
	}
	if _, err = Copy(t.Context(), source, target, q); err == nil {
		t.Fatal("followed destination symlink")
	}
}

func TestOversizeCopyStaysOutOfTheTarget(t *testing.T) {
	source, target, q, config := copyFixture(t)
	sourceConfig := accounts.Config(accounts.SessionRoot(source, q.Source.CreateID), q.Source.Account)
	put(t, sourceConfig, q.Path+"/large", strings.Repeat("x", FileLimit+1))
	if _, err := Copy(t.Context(), source, target, q); status.Code(err) != codes.ResourceExhausted {
		t.Errorf("direct copy: %v", err)
	}
	var in, out bytes.Buffer
	if err := json.NewEncoder(&in).Encode(q); err != nil {
		t.Fatal(err)
	}
	if err := ServeCopy(t.Context(), source, target, &in, &out); err != nil {
		t.Fatal("copy limit failed the helper", err)
	}
	if _, err := memorywire.ReadReply(out.Bytes()); status.Code(err) != codes.ResourceExhausted || !strings.Contains(err.Error(), "large") {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(config, q.TargetPath)); !os.IsNotExist(err) {
		t.Fatal("published an incomplete copy", err)
	}
}
