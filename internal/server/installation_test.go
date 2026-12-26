package server

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/workspace"
	"github.com/lesomnus/cxz/resource"
)

func TestAnInstallationKeepsItsID(t *testing.T) {
	f := newManagerFiles(t)
	version, err := f.installation.Version(t.Context(), &resource.EngineRequest{})
	if err != nil {
		t.Fatal(err)
	}
	id := version.GetInstallationId()
	if _, err := uuid.Parse(id); err != nil {
		t.Fatalf("%q: %v", id, err)
	}
	// Another manager over the same state is the same installation, whatever
	// its owner, container and image; one over another state is not.
	for _, v := range []struct {
		state string
		same  bool
	}{{f.state, true}, {t.TempDir(), false}} {
		db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "registry.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		m, err := workspace.New(db, v.state)
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close()
		m.Owner, m.Container, m.Image = "another", "another", "another"
		got, err := m.GetInstallationVersion(t.Context(), &api.Empty{})
		if err != nil || got.InstallationId == "" || (got.InstallationId == id) != v.same {
			t.Fatal(got, err)
		}
	}
}

func TestModelDefaultsAreTheInstallations(t *testing.T) {
	f := newManagerFiles(t)
	save := func(agent, model string) (*resource.InstallationModelDefaults, error) {
		return f.installation.SaveModelDefault(t.Context(), resource.SaveModelDefaultRequest_builder{Agent: &agent, Model: &model}.Build())
	}
	if _, err := save("codex", "gpt-6"); err != nil {
		t.Fatal(err)
	}
	saved, err := save("claude", "opus")
	if err != nil {
		t.Fatal(err)
	}
	read, err := f.installation.ModelDefaults(t.Context(), &resource.ModelDefaultsRequest{})
	if err != nil || !proto.Equal(read, saved) {
		t.Fatal(read, saved, err)
	}
	items := read.GetItems()
	if len(items) != 2 || items[0].GetAgent() != "claude" || items[0].GetModel() != "opus" || items[1].GetModel() != "gpt-6" {
		t.Fatal(items)
	}
	if _, err = save("codex", "two words"); status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}
	if saved, err = save("codex", ""); err != nil || len(saved.GetItems()) != 1 {
		t.Fatal(saved, err)
	}
}
