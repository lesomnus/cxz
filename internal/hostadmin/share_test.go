package hostadmin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/filemap"
	"github.com/lesomnus/cxz/internal/settings"
)

type shareFixture struct {
	t         *testing.T
	root      string
	topics    Topics
	published []filemap.Bundle
	fail      error
}

func newShareFixture(t *testing.T) *shareFixture {
	f := &shareFixture{t: t, root: t.TempDir()}
	f.topics = Topics{"share": Share{Root: f.root, Publish: func(_ context.Context, b filemap.Bundle) error {
		if f.fail == nil {
			f.published = append(f.published, b)
		}
		return f.fail
	}}}
	return f
}

func (f *shareFixture) do(method, path string, body, out any) (int, string) {
	f.t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		f.t.Fatal(err)
	}
	w := httptest.NewRecorder()
	f.topics.ServeHTTP(w, httptest.NewRequest(method, Prefix+"share"+path, strings.NewReader(string(data))))
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			f.t.Fatal(w.Code, w.Body, err)
		}
	}
	return w.Code, w.Body.String() + w.Header().Get(ChangeHeader)
}

func (f *shareFixture) list() (v Shared) {
	f.t.Helper()
	if status, said := f.do("GET", "", nil, &v); status != 200 {
		f.t.Fatal(status, said)
	}
	return v
}

func (f *shareFixture) want(status int, method, path string, body any) string {
	f.t.Helper()
	got, said := f.do(method, path, body, nil)
	if got != status {
		f.t.Fatalf("%s %s: %d %s", method, path, got, said)
	}
	return said
}

func file(path, revision, text string) map[string]any {
	return map[string]any{"path": path, "revision": revision, "data": []byte(text), "executable": false}
}

func TestSharedFilesAndTheirMappings(t *testing.T) {
	f := newShareFixture(t)
	if v := f.list(); len(v.Files)+len(v.Mappings) != 0 {
		t.Fatal(v)
	}
	if _, err := os.Stat(filemap.ShareDir(f.root)); !os.IsNotExist(err) {
		t.Fatal("looking made the directory", err)
	}
	f.want(200, "PUT", "/file", file("notes/a.md", "", "secret words"))
	if len(f.published) != 0 {
		t.Fatal("a file that no mapping has was published")
	}
	v := f.list()
	f.want(200, "PUT", "/mapping", map[string]any{"src": "notes", "dst": "${AGENT_CONFIG_DIR}/notes/", "agent": "claude", "revision": v.Revision})
	v = f.list()
	if len(f.published) != 1 || string(f.published[0].Files[0].Content) != "secret words" || !v.Files[0].Mapped || !v.Mappings[0].Shared || v.Mappings[0].Src != "${CXZ_SHARE_DIR}/notes" {
		t.Fatal(f.published, v)
	}
	var opened sharedContent
	if _, said := f.do("POST", "/open", v.Files[0], nil); !strings.Contains(said, "invalid") {
		t.Fatal(said)
	}
	at := map[string]any{"path": "notes/a.md", "revision": v.Files[0].Revision}
	if status, _ := f.do("POST", "/open", at, &opened); status != 200 || string(opened.Data) != "secret words" {
		t.Fatal(status, opened)
	}
	// The owner made it readable on the host, and it stays so.
	name := filepath.Join(filemap.ShareDir(f.root), "notes", "a.md")
	if err := os.Chmod(name, 0644); err != nil {
		t.Fatal(err)
	}
	f.want(409, "PUT", "/file", file("notes/a.md", v.Files[0].Revision, "lost"))
	f.want(409, "PUT", "/file", file("notes/a.md", "", "lost"))
	said := f.want(200, "PUT", "/file", file("notes/a.md", f.list().Files[0].Revision, "new words"))
	if info, err := os.Stat(name); err != nil || info.Mode().Perm() != 0644 || strings.Contains(said, "new words") || !strings.Contains(said, `saved shared file "notes/a.md" (9 bytes)`) {
		t.Fatal(info, err, said)
	}
	if len(f.published) != 2 {
		t.Fatal(len(f.published))
	}
	if entries, _ := os.ReadDir(filepath.Dir(name)); len(entries) != 1 {
		t.Fatal("a draft was left", entries)
	}

	// Saved on the host whether or not the Manager answers.
	f.fail = errors.New("no manager")
	var saved Saved
	if status, said := f.do("DELETE", "/file", map[string]any{"path": "notes/a.md", "revision": f.list().Files[0].Revision}, &saved); status != 200 || saved.Published || saved.Error != "no manager" || !strings.Contains(said, "not published") {
		t.Fatal(status, saved, said)
	}
	f.fail = nil
	f.want(200, "POST", "/sync", struct{}{})
	f.want(409, "DELETE", "/mapping", map[string]any{"dst": "${AGENT_CONFIG_DIR}/notes", "agent": "claude", "revision": "old"})
	f.want(404, "DELETE", "/mapping", map[string]any{"dst": "${AGENT_CONFIG_DIR}/notes", "revision": f.list().Revision})
	f.want(200, "DELETE", "/mapping", map[string]any{"dst": "${AGENT_CONFIG_DIR}/notes", "agent": "claude", "revision": f.list().Revision})
	if v := f.list(); len(v.Mappings) != 0 || len(f.published[len(f.published)-1].Files) != 0 {
		t.Fatal(v)
	}
}

func TestASharedFileStaysInTheDirectory(t *testing.T) {
	f := newShareFixture(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "key"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	dir := filemap.ShareDir(f.root)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for name, to := range map[string]string{"link": outside, "file": filepath.Join(outside, "key")} {
		if err := os.Symlink(to, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"", ".", "../x", "/etc/passwd", "a/../../x", "a\nb", "link/key", "file"} {
		for _, path := range []string{"/open", "/file"} {
			for _, method := range []string{"POST", "PUT", "DELETE"} {
				if (path == "/open") != (method == "POST") {
					continue
				}
				body := map[string]any{"path": name, "revision": ""}
				if method == "PUT" {
					body = file(name, "", "x")
				}
				if status, said := f.do(method, path, body, nil); status != 400 && status != 409 || strings.Contains(said, "private") {
					t.Errorf("%s %s %q: %d %s", method, path, name, status, said)
				}
			}
		}
		if name == "" || name == "." {
			continue // The directory itself, which a mapping may have.
		}
		if status, said := f.do("PUT", "/mapping", map[string]any{"src": name, "dst": "${WORKSPACE}/x", "revision": f.list().Revision}, nil); status < 400 || status >= 500 {
			t.Errorf("mapping of %q: %d %s", name, status, said)
		}
	}
	if v := f.list(); len(v.Skipped) != 2 || len(v.Files) != 0 || len(v.Mappings) != 0 {
		t.Fatal(v)
	}
	if b, _ := os.ReadFile(filepath.Join(outside, "key")); string(b) != "private" || len(f.published) != 0 {
		t.Fatal(string(b), f.published)
	}
}

func TestWhatCouldNotBeCopiedIsNotSaved(t *testing.T) {
	f := newShareFixture(t)
	if err := settings.Save(f.root, settings.Config{Files: []filemap.Mapping{
		{Src: "${CXZ_SHARE_DIR}", Dst: "${WORKSPACE}/shared"},
		{Src: "/nowhere/at/all", Dst: "${WORKSPACE}/other", Agent: "codex"},
	}}); err != nil {
		t.Fatal(err)
	}
	f.want(200, "PUT", "/file", file("a", "", "one"))
	if v := f.list(); v.Mappings[0].Error != "" || v.Mappings[1].Error == "" || v.Mappings[1].Shared {
		t.Fatal(v)
	}
	// One that is broken on the host does not keep a browser from removing it.
	f.want(200, "DELETE", "/mapping", map[string]any{"dst": "${WORKSPACE}/other", "agent": "codex", "revision": f.list().Revision})
	big := strings.Repeat("x", filemap.Limit)
	f.want(422, "PUT", "/file", file("b", "", big))
	f.want(413, "PUT", "/file", file("b", "", big+"x"))
	if v := f.list(); len(v.Files) != 1 || v.Files[0].Size != 3 {
		t.Fatal(v)
	}
	f.want(200, "PUT", "/file", file("b", "", "two"))
	for _, v := range f.list().Files {
		if v.Path == "b" {
			f.want(422, "PUT", "/file", file("b", v.Revision, big))
		}
	}
	if b, err := os.ReadFile(filepath.Join(filemap.ShareDir(f.root), "b")); err != nil || string(b) != "two" {
		t.Fatal("what was there is lost", err)
	}
	f.want(422, "PUT", "/mapping", map[string]any{"src": "a", "dst": "${WORKSPACE}/shared/b", "revision": f.list().Revision})
	f.want(400, "PUT", "/mapping", map[string]any{"src": "a", "dst": "../x", "revision": f.list().Revision})
	f.want(400, "PUT", "/mapping", map[string]any{"src": "a", "dst": "${WORKSPACE}/y", "agent": "other", "revision": f.list().Revision})
	f.want(200, "PUT", "/mapping", map[string]any{"src": "a", "dst": "${WORKSPACE}/y", "revision": f.list().Revision})
	f.want(409, "DELETE", "/file", map[string]any{"path": "a", "revision": f.list().Files[0].Revision})

	lock, err := core.Lock(filepath.Join(f.root, "settings.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	f.want(409, "PUT", "/file", file("c", "", "x"))
	f.want(404, "PUT", "", struct{}{})
}

func TestADirectoryGoesWithItsLastFile(t *testing.T) {
	f := newShareFixture(t)
	save := func(name string) {
		t.Helper()
		if status, said := f.do("PUT", "/file", sharedContent{sharedPath: sharedPath{Path: name}, Data: []byte("x")}, nil); status != 200 {
			t.Fatal(status, said)
		}
	}
	remove := func(name string) {
		t.Helper()
		for _, file := range f.list().Files {
			if file.Path == name {
				if status, said := f.do("DELETE", "/file", sharedPath{name, file.Revision}, nil); status != 200 {
					t.Fatal(status, said)
				}
				return
			}
		}
		t.Fatal("no", name)
	}
	there := func(name string) bool {
		_, err := os.Stat(filepath.Join(filemap.ShareDir(f.root), name))
		return err == nil
	}
	save("a/b/one")
	save("a/two")
	remove("a/b/one")
	if there("a/b") || !there("a/two") {
		t.Fatal("not only the emptied one is gone")
	}
	remove("a/two")
	if there("a") || !there(".") {
		t.Fatal("the emptied one stayed, or all is gone")
	}
	// A mapping copies whatever is in it, also what is put there later.
	save("m/n/one")
	if status, said := f.do("PUT", "/mapping", mappingInput{Src: "m", Dst: "/x/", Revision: f.list().Revision}, nil); status != 200 {
		t.Fatal(status, said)
	}
	remove("m/n/one")
	if there("m/n") || !there("m") || f.list().Mappings[0].Error != "" {
		t.Fatal("the source of a mapping", there("m/n"), there("m"), f.list().Mappings)
	}
}

// A mapping that the host made is of any file there. That it is broken is no
// reason to tell where and why in the answer to another change.
func TestARefusedMappingNamesNoFileOfTheHost(t *testing.T) {
	f := newShareFixture(t)
	secret := filepath.Join(t.TempDir(), "their secret")
	if err := settings.Save(f.root, settings.Config{Files: []filemap.Mapping{{Src: secret, Dst: "/x"}}}); err != nil {
		t.Fatal(err)
	}
	if status, said := f.do("PUT", "/file", sharedContent{sharedPath: sharedPath{Path: "a"}, Data: []byte("x")}, nil); status != 200 {
		t.Fatal(status, said)
	}
	status, said := f.do("PUT", "/mapping", mappingInput{Src: "a", Dst: "/y", Revision: f.list().Revision}, nil)
	if status != 422 || strings.Contains(said, "secret") || strings.Contains(said, f.root) {
		t.Error(status, said)
	}
	f.fail = &os.PathError{Op: "open", Path: secret, Err: os.ErrNotExist}
	if err := settings.Save(f.root, settings.Config{}); err != nil {
		t.Fatal(err)
	}
	if status, said = f.do("POST", "/sync", struct{}{}, nil); status != 200 || strings.Contains(said, "secret") || !strings.Contains(said, "error") {
		t.Error(status, said)
	}
}
