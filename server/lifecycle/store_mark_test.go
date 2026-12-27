package lifecycle

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/lesomnus/cxz/server/pd"
	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/valid"
)

// The store says whose it is, and another app's is refused before any of cxz's
// tables are made in it.
func TestStoreIsMarkedAndAnotherAppsIsRefused(t *testing.T) {
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "resources.db"), MaxOpenConns: 1}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for range 2 {
		if _, err := Build(t.Context(), db, notificationTestFixture(), nil); err != nil {
			t.Fatal(err)
		}
	}
	var app string
	if err := db.QueryRowContext(t.Context(), "SELECT app FROM storemark").Scan(&app); err != nil || app != pd.App {
		t.Fatal(app, err)
	}
	for _, query := range []string{"UPDATE storemark SET app='other'", "DROP TABLE skillactivation"} {
		if _, err := db.ExecContext(t.Context(), query); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Build(t.Context(), db, notificationTestFixture(), nil); !errors.Is(err, valid.ErrOtherApp) {
		t.Fatal("another app's store was taken:", err)
	}
	var tables int
	if err := db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM sqlite_master WHERE name='skillactivation'").Scan(&tables); err != nil || tables != 0 {
		t.Fatal("another app's store was changed:", tables, err)
	}
}
