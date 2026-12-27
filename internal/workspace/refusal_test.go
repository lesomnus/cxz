package workspace

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Someone adding a project by hand sees only this answer, so it has to say which
// rule the path broke and where the root is.
func TestBadWorkspacePathNamesTheRoot(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "workspaces")
	file := filepath.Join(root, "file")
	outside := filepath.Join(base, "outside")
	for _, dir := range []string{root, outside} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", filepath.Join(base, "registry.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := New(db, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	m.WorkspaceRoot, m.Owner = root, "0123456789abcdef01234567"
	for path, want := range map[string]codes.Code{
		"relative":                     codes.InvalidArgument,
		filepath.Join(root, "missing"): codes.NotFound,
		filepath.Join(file, "below"):   codes.InvalidArgument,
		file:                           codes.InvalidArgument,
		outside:                        codes.InvalidArgument,
		filepath.Join(root, "escape"):  codes.InvalidArgument,
	} {
		_, err := m.Register(t.Context(), path, "")
		_, startErr := m.StartContainer(t.Context(), &api.ProjectRequest{Workspace: path})
		for call, err := range map[string]error{"register": err, "start": startErr} {
			if status.Code(err) != want || !strings.Contains(status.Convert(err).Message(), root) || strings.Contains(err.Error(), "lstat") {
				t.Errorf("%s %s: %v", call, path, err)
			}
		}
	}
	if _, err := m.Register(t.Context(), root, ""); err != nil {
		t.Error("the root itself was refused:", err)
	}
}

// A central login is missing the same way a session's own can be: something to
// do first, not a server fault. A session login would not help, so the reason a
// client opens that dialog for must not be given.
func TestMissingCentralLoginIsAPrecondition(t *testing.T) {
	m := &Manager{Root: t.TempDir()}
	err := m.connectAccount(t.Context(), &Project{ID: "0123456789abcdef01234567"}, "work", "codex", accounts.BrokeredAccessToken)
	st := status.Convert(err)
	if st.Code() != codes.FailedPrecondition || len(st.Details()) != 1 {
		t.Fatal(err)
	}
	info, ok := st.Details()[0].(*errdetails.ErrorInfo)
	if !ok || info.Domain != "cxz.auth" || info.Reason != "CENTRAL_LOGIN_REQUIRED" || info.Metadata["account"] != "work" {
		t.Fatal(st.Details())
	}
	err = m.connectAccount(t.Context(), &Project{ID: "0123456789abcdef01234567"}, "work", "claude", accounts.BrokeredAccessToken)
	if account, ok := accounts.RequiredCentralLogin(err); !ok || account != "work" || !strings.Contains(err.Error(), "claude setup-token") {
		t.Fatal("a new Claude account without a token:", err)
	}
	if _, _, ok := accounts.RequiredProjectLogin(err, "work", ""); ok {
		t.Fatal("a central login was offered as a session login")
	}
}
