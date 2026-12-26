package hostadmin

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestAnErrorOfTheHostNamesNoFileOfIt(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("save: %w", &fs.PathError{Op: "open", Path: "/home/me/My Files/x", Err: fs.ErrPermission}), "save: open <path>: permission denied"},
		{&os.LinkError{Op: "rename", Old: "/a b/c", New: "/d e/f", Err: fs.ErrExist}, "rename <path> <path>: file already exists"},
		{errors.Join(errors.New("first"), &fs.PathError{Op: "open", Path: "/a b", Err: fs.ErrNotExist}), "first"},
		{errors.New("already running: /home/me/.local/state/cxz/install.lock"), "already running: <path>"},
		{errors.New("failed to read /home/me/.env: line 1: x\nSECRET=1"), "failed to read <path>: line 1: x"},
		{errors.New(`mount "/srv/data" or ~/x, ~me/y or path=/a/b.`), `mount "<path>" or <path>, <path> or path=<path>.`},
		// These are no files of the host.
		{errors.New("pull ghcr.io/a/b:1 from https://ghcr.io/v2/ failed 3/4 times"), "pull ghcr.io/a/b:1 from https://ghcr.io/v2/ failed 3/4 times"},
		{errors.New("source ${CXZ_SHARE_DIR}/a: and/or not a regular file"), "source ${CXZ_SHARE_DIR}/a: and/or not a regular file"},
	} {
		if got := Plain(tc.err); got != tc.want {
			t.Errorf("%q: %q, not %q", tc.err, got, tc.want)
		}
	}
	// Whatever nobody thought of goes through it too.
	w := httptest.NewRecorder()
	Fail(w, &fs.PathError{Op: "open", Path: "/home/me/x", Err: fs.ErrNotExist})
	if w.Code != 500 || strings.Contains(w.Body.String(), "/home/me") {
		t.Error(w.Code, w.Body)
	}
}
