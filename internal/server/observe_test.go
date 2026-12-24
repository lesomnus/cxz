package server

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/cxz/server/lifecycle"
	"github.com/lesomnus/payday/config"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Erasing a session removes the files the observer watches, so the observer
// asks for a session that is gone. That is the erase working. See cxz#397.
func TestProjectingAnErasedSessionIsNotAFailure(t *testing.T) {
	t.Setenv("CXZ_PROJECT_ID", "")
	s, m, _ := projectionFixture(t)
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
	if _, err = s.EraseSession(t.Context(), purgeIn(m.ID, false)); err != nil {
		t.Fatal(err)
	}
	// Stop relies on the refresh itself still saying so.
	if err = layer.RefreshSession(t.Context(), m.ID); status.Code(err) != codes.NotFound {
		t.Fatal("refreshing an erased session did not report it gone", err)
	}
	var log bytes.Buffer
	if err = s.projectChanged(t.Context(), m.ID, layer.RefreshSession, &log); err != nil || log.Len() != 0 {
		t.Fatal("an erased session was reported as a failure", err, log.String())
	}
	// An import stages its files beside the sessions.
	if err = s.projectChanged(t.Context(), ".cxz-import-1", layer.RefreshSession, &log); err != nil || log.Len() != 0 {
		t.Fatal("a directory that is no session was reported as a failure", err, log.String())
	}
}

func TestAFailedProjectionNamesTheSession(t *testing.T) {
	s, m, _ := projectionFixture(t)
	for _, want := range []error{
		context.DeadlineExceeded,
		// Something the session refers to is missing, but the session is here.
		status.Error(codes.NotFound, "project not found"),
	} {
		var log bytes.Buffer
		err := s.projectChanged(t.Context(), m.ID, func(context.Context, string) error { return want }, &log)
		if err != want {
			t.Fatal("the observer was not told to retry", err)
		}
		if line := log.String(); !strings.Contains(line, m.ID) || !strings.Contains(line, " after ") || !strings.Contains(line, want.Error()) {
			t.Fatal("the failure does not say what was not updated", line)
		}
	}
}
