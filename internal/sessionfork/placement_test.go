package sessionfork_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/sessionfork"
	"github.com/lesomnus/cxz/internal/supervisor"
)

// A fork onto another connection cannot inherit the source's project or login:
// neither exists there. The child is placed instead, and its provider history
// arrives rather than being copied out of a profile on this filesystem.
func TestForkOntoAnotherPlacementAndSuppliedHistory(t *testing.T) {
	for _, agent := range []string{"claude", "codex"} {
		t.Run(agent, func(t *testing.T) {
			root, source, events := fixture(t, agent)
			snapshot := supervisor.Replay(events)

			// Nothing of the source's installation is here: a different root,
			// a different project, a different account with its own login.
			target := t.TempDir()
			if err := core.Prepare(target); err != nil {
				t.Fatal(err)
			}
			credential := []byte(`{"claudeAiOauth":{"accessToken":"elsewhere"}}`)
			if agent == "codex" {
				credential = []byte(`{"tokens":{"access_token":"elsewhere"}}`)
			}
			profile := accounts.SessionRoot(target, "child-elsewhere")
			if err := accounts.Install(profile, "away", agent, credential); err != nil {
				t.Fatal(err)
			}
			placement := &sessionfork.Placement{
				ProjectID:   "other-project",
				Workspace:   "/elsewhere",
				Account:     "away",
				AuthBackend: accounts.ProjectLocalOAuth,
				AuthBinding: accounts.BindingID("other-project", "away", accounts.ProjectLocalOAuth),
			}
			supplied := &recordingHistory{name: "arrived.jsonl", vendor: snapshot.VendorID}
			child, err := sessionfork.Prepare(context.Background(), target, source, snapshot, events, sessionfork.Request{
				ID:        strings.Repeat("c", 24),
				ClientID:  "child-elsewhere",
				RunID:     snapshot.RunID,
				Placement: placement,
				History:   supplied,
			})
			if err != nil {
				t.Fatal(err)
			}
			if child.ProjectID != "other-project" || child.Workspace != "/elsewhere" {
				t.Fatal("the child kept the source's project", child.ProjectID, child.Workspace)
			}
			if child.Account != "away" || child.AuthBinding != placement.AuthBinding {
				t.Fatal("the child kept the source's login", child.Account, child.AuthBinding)
			}
			// Still a fork: it resumes the parent's provider conversation, from
			// the transcript that arrived rather than one copied locally.
			if child.Fork == nil || child.Fork.VendorID != snapshot.VendorID {
				t.Fatal("fork origin lost", child.Fork)
			}
			if child.Fork.NativePath != supplied.written {
				t.Fatal("native path is not the transcript that arrived", child.Fork.NativePath)
			}
			if !strings.HasPrefix(supplied.folder, accounts.Config(profile, "away")) {
				t.Fatal("history was written outside the child's own profile", supplied.folder)
			}
			// The source's installation is untouched: this is a copy, and the
			// parent is somewhere else entirely.
			if _, err := os.Stat(core.Dir(root, child.ID)); !os.IsNotExist(err) {
				t.Fatal("the child appeared in the source's root", err)
			}
			// The conversation came across whole and belongs to the child.
			raw, err := os.ReadFile(filepath.Join(core.Dir(target, child.ID), "session.json"))
			if err != nil {
				t.Fatal(err)
			}
			var manifest core.Session
			if err := json.Unmarshal(raw, &manifest); err != nil {
				t.Fatal(err)
			}
			if manifest.ID != child.ID || manifest.Account != "away" {
				t.Fatal("manifest does not describe the placed child", manifest.ID, manifest.Account)
			}
		})
	}
}

// A placement whose binding does not match its project and account is refused
// before anything is written, rather than at the child's first start.
func TestForkRefusesAPlacementWithAMismatchedBinding(t *testing.T) {
	root, source, events := fixture(t, "claude")
	snapshot := supervisor.Replay(events)
	target := t.TempDir()
	if err := core.Prepare(target); err != nil {
		t.Fatal(err)
	}
	_, err := sessionfork.Prepare(context.Background(), target, source, snapshot, events, sessionfork.Request{
		ID:       strings.Repeat("d", 24),
		ClientID: "child-mismatch",
		RunID:    snapshot.RunID,
		Placement: &sessionfork.Placement{
			ProjectID:   "other-project",
			Workspace:   "/elsewhere",
			Account:     "away",
			AuthBackend: accounts.ProjectLocalOAuth,
			AuthBinding: accounts.BindingID("a-different-project", "away", accounts.ProjectLocalOAuth),
		},
	})
	if err == nil {
		t.Fatal("a binding for another project was accepted")
	}
	if _, statErr := os.Stat(core.Dir(target, strings.Repeat("d", 24))); !os.IsNotExist(statErr) {
		t.Fatal("a refused placement left the child's directory behind")
	}
	_ = root
}

type recordingHistory struct {
	name, vendor    string
	folder, written string
}

func (h *recordingHistory) Write(_ context.Context, folder, vendor string) (string, error) {
	h.folder, h.vendor = folder, vendor
	path := filepath.Join(folder, "workspace", h.name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte("arrived over the link\n"), 0600); err != nil {
		return "", err
	}
	h.written = path
	return path, nil
}
