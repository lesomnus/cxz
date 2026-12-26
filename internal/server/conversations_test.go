package server

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/workspace"
)

// The manager's own database has no events, so a session it cannot find a store
// for used to be read from there and reported as an error at every start.
func TestManagerIndexesNothingForASessionWithoutAStore(t *testing.T) {
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "cxz.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &Server{db: db, manager: &workspace.Manager{}}
	n, last, err := s.ingestStored(t.Context(), core.Session{ID: "222222222222222222222222"}, 7)
	if n != 0 || last != 7 || err != nil {
		t.Fatal(n, last, err)
	}
}
