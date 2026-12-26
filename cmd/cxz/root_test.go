package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/cxzupdate"
)

// The session list of an older cxz leaves what it had open for the version that
// replaces it, which has no list to come back to.
func TestReopenedSession(t *testing.T) {
	root := t.TempDir()
	ctx := cxzupdate.WithClient(t.Context(), root)
	if _, s := reopenedSession(ctx, "asked"); s != "asked" {
		t.Fatal(s)
	}
	left := cxzupdate.Resume{Revision: cxzupdate.Current().Revision, Session: "work::open", Position: 12}
	if err := core.WriteJSON(cxzupdate.ResumePath(root), left); err != nil {
		t.Fatal(err)
	}
	if _, s := reopenedSession(ctx, "asked"); s != "work::open" {
		t.Fatal(s)
	}
	if _, s := reopenedSession(ctx, "asked"); s != "asked" {
		t.Fatal("reopened twice", s)
	}
}

// An update that cannot be installed is told apart from a conversation that
// ended badly, and is not tried again at every launch.
func TestUnusableUpdateIsGivenUp(t *testing.T) {
	root := t.TempDir()
	r := cxzupdate.Release{Revision: strings.Repeat("b", 40), Sequence: 1}
	restart := &cxzupdate.Restart{Client: cxzupdate.Client{Root: root, Executable: filepath.Join(root, "cxz")}, Candidate: filepath.Join(root, "missing"), Release: r}
	attempt := func() cxzupdate.State {
		t.Helper()
		if err := cxzupdate.Save(root, cxzupdate.State{Release: &r}); err != nil {
			t.Fatal(err)
		}
		err := runFrontendReplacement(restart, os.Environ(), make(chan os.Signal))
		if refused := (*notApplied)(nil); !errors.As(err, &refused) {
			t.Fatal(err)
		}
		s, err := cxzupdate.Load(root)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if s := attempt(); s.State != "failed" || s.RetryAllowed() {
		t.Fatal(s)
	}

	// Another process installing it is not a failure of the release.
	lock, err := core.Lock(filepath.Join(root, "self-update.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if s := attempt(); !s.RetryAllowed() {
		t.Fatal(s)
	}
}
