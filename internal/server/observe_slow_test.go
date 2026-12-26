package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/cxz/server/lifecycle"
	"github.com/lesomnus/payday/config"
)

// A supervisor that does not answer used to take the whole budget of a
// projection. What the session had recorded was then read in its place, and
// saving that failed with the budget gone: on every attempt, for as long as the
// supervisor stayed busy, the listed state did not move. See cxz#397.
func TestASessionIsProjectedWhileItsSupervisorIsBusy(t *testing.T) {
	t.Setenv("CXZ_PROJECT_ID", "")
	s, m, l := projectionFixture(t)
	m.ProjectID, m.Account, m.AuthBackend = "project", "work", accounts.ProjectLocalOAuth
	m.AuthBinding = accounts.BindingID(m.ProjectID, m.Account, m.AuthBackend)
	manifest, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE sessions SET manifest=? WHERE id=?", manifest, m.ID); err != nil {
		t.Fatal(err)
	}
	record(t, l, core.Event{SessionID: m.ID, Kind: "state", Text: "working", RunID: "run"})
	sock := core.Socket(s.root, m.ID)
	if err := os.MkdirAll(filepath.Dir(sock), 0700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "resources.db"), MaxOpenConns: 1}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	stack, err := lifecycle.Build(t.Context(), db, s, nil)
	if err != nil {
		t.Fatal(err)
	}
	layer, _ := resource.Find[lifecycle.Layer](stack)
	if _, err = layer.Next().Project().Add(t.Context(), resource.ProjectAddRequest_builder{Id: projectid.Bytes(m.ProjectID), Workspace: "/w"}.Build()); err != nil {
		t.Fatal(err)
	}
	listed := func() string {
		page, err := layer.Next().Session().List(t.Context(), &resource.SessionListRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if len(page.GetItems()) != 1 {
			return ""
		}
		return page.GetItems()[0].GetStatus().GetState()
	}
	for _, state := range []string{"working", "idle"} {
		record(t, l, core.Event{SessionID: m.ID, Kind: "state", Text: state, RunID: "run"})
		var log bytes.Buffer
		if err = s.projectChanged(t.Context(), m.ID, layer.RefreshSession, &log); err != nil {
			t.Error(err, log.String())
		}
		if got := listed(); got != state {
			t.Errorf("listed as %q, and it recorded %q", got, state)
		}
	}
}

// One long read of a conversation held up the observer, and with it every other
// session, however little time a projection is meant to take.
func TestAProjectionDoesNotOutwaitItsBudget(t *testing.T) {
	s, m, _ := projectionFixture(t)
	p, err := s.lockProjection(t.Context(), m)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := s.lockProjection(ctx, m)
		done <- err
	}()
	select {
	case err = <-done:
	case <-time.After(10 * time.Second):
		err = nil
	}
	if err == nil || !strings.Contains(err.Error(), "waiting for another read of the session") {
		t.Error("a projection waited past its budget, or did not say for what:", err)
	}
	p.mu.Unlock()
	// The one that gave up left the lock usable.
	if p, err = s.lockProjection(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	p.mu.Unlock()
}
