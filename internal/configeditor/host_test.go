package configeditor

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/projectconfig"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/cxz/internal/workspace"
)

type hostFixture struct {
	Editor
	published int
}

func newHostFixture(t *testing.T) *hostFixture {
	f := &hostFixture{}
	f.Editor = Editor{
		Root:    t.TempDir(),
		Publish: func(context.Context, projectconfig.Spec) error { f.published++; return nil },
		Access: func(ctx context.Context, spec projectconfig.Spec) ([]string, error) {
			return workspace.SharedAccess(ctx, spec, strings.Repeat("o", 24))
		},
	}
	return f
}

type hostReply struct {
	Result
	Message  string
	Findings []string
}

// put saves text as the one file, or files, of kind as it is now.
func (f *hostFixture) put(t *testing.T, kind string, files map[string]string, agreed ...string) (int, hostReply, string) {
	t.Helper()
	var now Document
	r := httptest.NewRecorder()
	f.Host().ServeHTTP(r, httptest.NewRequest(http.MethodGet, hostadmin.Prefix+Topic+"/"+kind, nil))
	if err := json.Unmarshal(r.Body.Bytes(), &now); err != nil || r.Code != http.StatusOK {
		t.Fatal(r.Code, r.Body)
	}
	in := hostInput{Revision: now.Revision, Files: Files{}, Agreed: agreed}
	for name, data := range files {
		in.Files[name] = projectconfig.TemplateFile{Data: []byte(data)}
	}
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	f.Host().ServeHTTP(w, httptest.NewRequest(http.MethodPut, hostadmin.Prefix+Topic+"/"+kind, bytes.NewReader(body)))
	var out hostReply
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(w.Code, w.Body, err)
	}
	return w.Code, out, w.Header().Get(hostadmin.ChangeHeader)
}

func (f *hostFixture) standing(t *testing.T) Standing {
	t.Helper()
	w := httptest.NewRecorder()
	f.Host().ServeHTTP(w, httptest.NewRequest(http.MethodGet, hostadmin.Prefix+Topic, nil))
	var out Standing
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body)
	}
	return out
}

func compose(text string) map[string]string { return map[string]string{projectconfig.Filename: text} }

func TestABrowserEditsTheComposeOverride(t *testing.T) {
	f := newHostFixture(t)
	path := filepath.Join(f.Root, projectconfig.Filename)
	saved := func() string { b, _ := os.ReadFile(path); return string(b) }
	if v := f.standing(t); v != (Standing{}) {
		t.Fatalf("%+v", v)
	}
	const limits = "# Mine\nservices:\n  ${DEVCONTAINER_SERVICE}:\n    cpus: 2\n"
	code, out, said := f.put(t, "compose", compose(limits))
	if code != http.StatusOK || !out.Published || saved() != limits || said != "the shared Compose override saved" || !f.standing(t).Compose {
		t.Fatal(code, out, said, saved())
	}

	// What it gives to containers has to be agreed to, as it is said.
	const mount = limits + "    volumes: ['/srv:/srv']\n"
	code, out, said = f.put(t, "compose", compose(mount))
	if code != http.StatusConflict || len(out.Findings) != 1 || !strings.Contains(out.Findings[0], `"/srv"`) || said != "" || saved() != limits {
		t.Fatal(code, out, said, saved())
	}
	asked := out.Findings
	const other = limits + "    volumes: ['/:/srv']\n"
	if code, out, _ = f.put(t, "compose", compose(other), asked...); code != http.StatusConflict || !strings.Contains(out.Findings[0], `"/"`) || saved() != limits {
		t.Fatal("agreed to something else", code, out, saved())
	}
	if code, _, said = f.put(t, "compose", compose(mount), asked...); code != http.StatusOK || said != `the shared Compose override saved, agreeing to access to the host: `+strings.Join(strings.Fields(asked[0]), " ") || !strings.Contains(said, `mounts a host path outside the workspace: "/srv"`) || saved() != mount {
		t.Fatal(code, said, saved())
	}
	// It is not asked about again, nor when it is taken out.
	for _, text := range []string{mount + "# more\n", limits} {
		if code, out, _ = f.put(t, "compose", compose(text)); code != http.StatusOK || saved() != text {
			t.Fatal(code, out, saved())
		}
	}

	published := f.published
	for _, text := range []string{"services: [\n", "{} {}\n"} {
		if code, out, _ = f.put(t, "compose", compose(text)); code != http.StatusUnprocessableEntity || saved() != limits || strings.Contains(out.Message, "\n") {
			t.Fatal(code, out, saved())
		}
	}
	if f.published != published {
		t.Fatal("published what was refused")
	}
}

// The host itself reads what an override includes and its variables, with the
// rights of whoever runs cxz there, and both end up where a browser sees them.
func TestABrowserAddsNothingThatTheHostReads(t *testing.T) {
	t.Setenv("CXZ_TEST_SECRET", "hunter2")
	f := newHostFixture(t)
	path := filepath.Join(f.Root, projectconfig.Filename)
	write(t, filepath.Join(f.Root, "extra.yaml"), "services:\n  cache:\n    image: redis:7\n")
	write(t, filepath.Join(f.Root, "secret.yaml"), "token: hunter2\n")
	const own = "include: [extra.yaml]\nservices:\n  a:\n    image: ${HOME}\n"
	write(t, path, own)
	for _, text := range []string{
		"include: [extra.yaml, secret.yaml]\n",
		"include: [{path: extra.yaml, env_file: secret.yaml}]\n",
		"include: [./secret.yaml]\n",
		"services: {a: {extends: {file: secret.yaml, service: x}}}\n",
		own + "    command: ${CXZ_TEST_SECRET}\n",
		own + "    environment: [CXZ_TEST_SECRET]\n",
		"secrets: {s: {environment: CXZ_TEST_SECRET}}\n",
		"services: {a: {provider: {type: ./plugin}}}\n",
	} {
		code, out, said := f.put(t, "compose", compose(text))
		if code != http.StatusForbidden && code != http.StatusUnprocessableEntity || strings.Contains(out.Message, "hunter2") || said != "" {
			t.Errorf("%s: %d %+v", text, code, out)
		}
		if b, _ := os.ReadFile(path); string(b) != own {
			t.Fatalf("%s was saved", text)
		}
	}
	// What is there stays, and the rest can be edited.
	if code, out, _ := f.put(t, "compose", compose(own+"    cpus: 2\n")); code != http.StatusOK {
		t.Fatal(code, out)
	}
}

// What Compose has read of the host by the time it fails is in what it says, so
// it is not asked about a file that would have it read more.
func TestARefusalTellsNothingOfTheHost(t *testing.T) {
	t.Setenv("CXZ_TEST_SECRET", "host-value")
	f := newHostFixture(t)
	secret := filepath.Join(f.Root, "secret")
	if err := os.WriteFile(secret, []byte("not: [host-value"), 0600); err != nil {
		t.Fatal(err)
	}
	const service = "services:\n  dev:\n"
	for _, text := range []string{
		service + "    ports: ['${UID}${CXZ_TEST_SECRET}']\n",
		service + "    extends: {file: " + secret + ", service: dev}\n",
		service + "    extends: {file: " + secret + "-absent, service: dev}\n",
		"include: [" + secret + "]\n" + service + "    cpus: 2\n",
		"include: [{path: /none, env_file: " + secret + "}]\n" + service + "    cpus: 2\n",
	} {
		code, out, _ := f.put(t, "compose", compose(text))
		if code != http.StatusForbidden || !strings.Contains(out.Message, "added on the host only") || strings.Contains(out.Message, "host-value") {
			t.Error(text, code, out.Message)
		}
	}
}

// The host may have variables and files in there already, which stay. They are not
// told by an edit of the rest that goes wrong, nor by what it is asked about.
func TestWhatTheHostHasInAFileIsNotToldByAnEdit(t *testing.T) {
	t.Setenv("CXZ_TEST_SECRET", "/host-value")
	t.Setenv("CXZ_TEST_PORT", "8080")
	f := newHostFixture(t)
	path := filepath.Join(f.Root, projectconfig.Filename)
	const own = "services:\n  dev:\n    image: ${CXZ_TEST_SECRET}\n    ports: ['${CXZ_TEST_PORT}:80']\n    volumes:\n"
	const mount = "      - '${CXZ_TEST_SECRET}:/x'\n"
	write(t, path, own+mount)
	private := func(out hostReply) bool {
		said := out.Message + strings.Join(out.Findings, "") + out.Error
		return !strings.Contains(said, "host-value") && !strings.Contains(said, f.Root) && !strings.Contains(said, "8080")
	}
	for _, text := range []string{
		own + mount + "    dns: ['${CXZ_TEST_SECRET}']\n",
		own + mount + "      - '/a${CXZ_TEST_SECRET}:/y'\n",
		own + mount + "      - {type: bind, source: '${CXZ_TEST_SECRET}', target: /y}\n",
		strings.Replace(own+mount, "${CXZ_TEST_PORT}:80", "${CXZ_TEST_SECRET}:80", 1),
	} {
		if code, out, _ := f.put(t, "compose", compose(text)); code != http.StatusForbidden || !private(out) {
			t.Error(text, code, out)
		}
	}
	// One that Compose refuses with their values in it, or for something else.
	for _, text := range []string{
		strings.Replace(own+mount, "${CXZ_TEST_PORT}:80']", "${CXZ_TEST_PORT}:80', '99999999:1']", 1),
		strings.Replace(own+mount, "${CXZ_TEST_PORT}:80']", "${CXZ_TEST_PORT}:80', 'a:b:c:d']", 1),
	} {
		if code, out, _ := f.put(t, "compose", compose(text)); code != http.StatusUnprocessableEntity || out.Message == "" || !private(out) {
			t.Error(text, code, out)
		}
	}
	// Another mount before the one of the host is all that is asked about.
	code, out, _ := f.put(t, "compose", compose(own+"      - '/srv:/y'\n"+mount))
	if code != http.StatusConflict || len(out.Findings) != 1 || !strings.Contains(out.Findings[0], `"/srv"`) || !private(out) {
		t.Error(code, out)
	}
	if code, out, _ := f.put(t, "compose", compose(own+mount+"    cpus: 2\n")); code != http.StatusOK {
		t.Error("the rest cannot be edited", code, out)
	}
}

func TestAFileThatCannotBeResolvedSaysNothingOfTheHost(t *testing.T) {
	f := newHostFixture(t)
	private := func(out hostReply) bool {
		return !strings.Contains(out.Message+out.Error, "host-value") && !strings.Contains(out.Message+out.Error, f.Root)
	}
	// What is wrong with the text itself is said.
	code, out, _ := f.put(t, "compose", compose("services:\n  dev:\n    ports: ['a:b:c:d']\n"))
	if code != http.StatusUnprocessableEntity || !strings.Contains(out.Message, "Invalid ip address a:b") || !private(out) {
		t.Error(code, out)
	}
	write(t, filepath.Join(f.Root, ".env"), "host-value is not one\n")
	if code, out, _ = f.put(t, "compose", compose("services: {dev: {cpus: 2}}\n")); code != http.StatusUnprocessableEntity || !strings.Contains(out.Message, "cxz edit docker-compose") || !private(out) {
		t.Error(code, out)
	}
	if err := os.Remove(filepath.Join(f.Root, ".env")); err != nil {
		t.Fatal(err)
	}
	f.Publish = func(context.Context, projectconfig.Spec) error {
		return &os.PathError{Op: "dial", Path: filepath.Join(f.Root, "run"), Err: os.ErrNotExist}
	}
	if code, out, _ = f.put(t, "compose", compose("services: {dev: {cpus: 2}}\n")); code != http.StatusOK || out.Published || out.Error == "" || !private(out) {
		t.Error(code, out)
	}
	if runtime.GOOS != "linux" {
		return
	}
	// The template is resolved together with what the host's own file says.
	write(t, filepath.Join(f.Root, projectconfig.Filename), "include: ["+f.Root+"/host-value]\n")
	if code, out, _ = f.put(t, "template", map[string]string{"devcontainer.json": `{"image":"alpine"}`}); code != http.StatusUnprocessableEntity || !private(out) {
		t.Error(code, out)
	}
	write(t, filepath.Join(f.Root, settings.Filename), "{host-value")
	r := httptest.NewRecorder()
	f.Host().ServeHTTP(r, httptest.NewRequest(http.MethodPut, hostadmin.Prefix+Topic+"/compose", strings.NewReader(`{"revision":"x","files":{}}`)))
	if r.Code < 400 || strings.Contains(r.Body.String(), f.Root) || strings.Contains(r.Body.String(), "host-value") {
		t.Error(r.Code, r.Body)
	}
}

func TestABrowserEditsTheTemplate(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("directory exchange requires Linux")
	}
	f := newHostFixture(t)
	config := func() string {
		b, _ := os.ReadFile(filepath.Join(f.Root, projectconfig.TemplateDirectory, "devcontainer.json"))
		return string(b)
	}
	const plain = `{"image":"alpine"}`
	if code, out, _ := f.put(t, "template", map[string]string{"devcontainer.json": plain, "setup.sh": "x"}); code != http.StatusOK || config() != plain || !f.standing(t).Template {
		t.Fatal(code, out, config())
	}
	const privileged = `{"image":"alpine","privileged":true}`
	code, out, _ := f.put(t, "template", map[string]string{"devcontainer.json": privileged})
	if code != http.StatusConflict || len(out.Findings) != 1 || config() != plain {
		t.Fatal(code, out, config())
	}
	code, out, said := f.put(t, "template", map[string]string{"devcontainer.json": privileged}, out.Findings...)
	if code != http.StatusOK || config() != privileged || !strings.HasSuffix(said, `agreeing to access to the host: the default template: - "/privileged": privileged container requested`) {
		t.Fatal(code, out, said, config())
	}
	const command = `{"image":"alpine","initializeCommand":"./setup.sh"}`
	if code, out, _ = f.put(t, "template", map[string]string{"devcontainer.json": command, "setup.sh": "x"}, "anything"); code != http.StatusForbidden || config() != privileged {
		t.Fatal(code, out, config())
	}
	// Its Compose files are no way around that.
	for _, text := range []string{"services: {dev: {provider: {type: ./x}}}", "include: [/etc/passwd]\nservices: {dev: {image: x}}", "services: {dev: {image: $CXZ_TEST_SECRET}}"} {
		if code, out, _ = f.put(t, "template", map[string]string{"devcontainer.json": `{"dockerComposeFile":"c.yaml","service":"dev","workspaceFolder":"/w"}`, "c.yaml": text}, "anything"); code != http.StatusForbidden || config() != privileged {
			t.Fatal(text, code, out, config())
		}
	}
	// One that the host's owner gave a command stays theirs, with its scripts.
	write(t, filepath.Join(f.Root, projectconfig.TemplateDirectory, "devcontainer.json"), command)
	if code, out, _ = f.put(t, "template", map[string]string{"devcontainer.json": command, "setup.sh": "y"}); code != http.StatusForbidden || f.standing(t).TemplateLocked == "" {
		t.Fatal(code, out)
	}
	if code, _, said := f.put(t, "template", nil); code != http.StatusOK || said != "the default devcontainer template reset to the built-in one" || f.standing(t).Template {
		t.Fatal(code, said)
	}
}

func TestWhatWasAgreedToIsNamedInOneBoundedLine(t *testing.T) {
	if got := named([]string{"a:  - \"/x\":\n b", "c"}); got != `a: - "/x": b; c` {
		t.Fatal(got)
	}
	long := strings.Repeat("x", maxNamed-10)
	if got := named([]string{"first", long, long, "last"}); got != "first; "+long+"; and 2 more that are too long to name" {
		t.Fatal(len(got), got[max(0, len(got)-60):])
	}
}

// A browser reads and replaces the installation's two sources. A link in their
// place would make that some other file of the host.
func TestABrowserFollowsNoLinkToAnotherFile(t *testing.T) {
	const theirs = "services: {a: {image: theirs}}\n"
	for _, tc := range []struct {
		name, kind string
		// place puts the link in root, to outside, which has theirs in it.
		place func(t *testing.T, root, outside string) error
	}{
		{"the override", "compose", func(t *testing.T, root, outside string) error {
			return os.Symlink(filepath.Join(outside, "file"), filepath.Join(root, projectconfig.Filename))
		}},
		{"the override, to nothing", "compose", func(t *testing.T, root, outside string) error {
			return os.Symlink(filepath.Join(outside, "none"), filepath.Join(root, projectconfig.Filename))
		}},
		{"its directory", "compose", func(t *testing.T, root, outside string) error {
			write(t, filepath.Join(root, "settings.jsonc"), `{"devcontainer":{"compose":"own/file"}}`)
			return os.Symlink(outside, filepath.Join(root, "own"))
		}},
		{"its directory, without the file", "compose", func(t *testing.T, root, outside string) error {
			write(t, filepath.Join(root, "settings.jsonc"), `{"devcontainer":{"compose":"own/none"}}`)
			return os.Symlink(outside, filepath.Join(root, "own"))
		}},
		{"the template", "template", func(t *testing.T, root, outside string) error {
			return os.Symlink(outside, filepath.Join(root, projectconfig.TemplateDirectory))
		}},
		{"a file of the template", "template", func(t *testing.T, root, outside string) error {
			write(t, filepath.Join(root, projectconfig.TemplateDirectory, "devcontainer.json"), `{"image":"alpine"}`)
			return os.Symlink(filepath.Join(outside, "file"), filepath.Join(root, projectconfig.TemplateDirectory, "more"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHostFixture(t)
			outside := t.TempDir()
			write(t, filepath.Join(outside, "file"), theirs)
			ask := func(method, path, body string) *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				f.Host().ServeHTTP(w, httptest.NewRequest(method, hostadmin.Prefix+Topic+path, strings.NewReader(body)))
				return w
			}
			// The revision is one that would have been good before the link.
			var now Document
			if err := json.Unmarshal(ask("GET", "/"+tc.kind, "").Body.Bytes(), &now); err != nil || now.Revision == "" {
				t.Fatal(err)
			}
			if err := tc.place(t, f.Root, outside); err != nil {
				t.Skip(err)
			}
			if w := ask("GET", "/"+tc.kind, ""); w.Code < 400 || strings.Contains(w.Body.String(), "theirs") {
				t.Error("read", w.Code, w.Body)
			}
			// Nor does knowing what is there help.
			revisions := []string{now.Revision}
			if cfg, err := settings.Load(f.Root); err != nil {
				t.Fatal(err)
			} else if v, err := f.read(tc.kind, cfg); err == nil {
				revisions = append(revisions, v.document.Revision)
			}
			name := map[string]string{"compose": projectconfig.Filename, "template": "devcontainer.json"}[tc.kind]
			for _, revision := range revisions {
				body, _ := json.Marshal(hostInput{Revision: revision, Files: Files{name: {Data: []byte("{}\n")}}})
				if w := ask("PUT", "/"+tc.kind, string(body)); w.Code < 400 || w.Header().Get(hostadmin.ChangeHeader) != "" {
					t.Error("saved", w.Code, w.Body)
				}
			}
			entries, _ := os.ReadDir(outside)
			if b, _ := os.ReadFile(filepath.Join(outside, "file")); string(b) != theirs || len(entries) != 1 || f.published != 0 {
				t.Error("changed", string(b), entries, f.published)
			}
			v := f.standing(t)
			if locked := map[string]string{"compose": v.ComposeLocked, "template": v.TemplateLocked}[tc.kind]; locked == "" {
				t.Errorf("%+v", v)
			}
		})
	}
}

func TestAStaleEditorSavesNothing(t *testing.T) {
	f := newHostFixture(t)
	w := httptest.NewRecorder()
	f.Host().ServeHTTP(w, httptest.NewRequest(http.MethodPut, hostadmin.Prefix+Topic+"/compose", strings.NewReader(`{"revision":"old","files":{"docker-compose.yaml":{"data":""}}}`)))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "changed since") {
		t.Fatal(w.Code, w.Body)
	}
	for _, tc := range [][2]string{{"POST", "/compose"}, {"PUT", ""}, {"PUT", "/other"}, {"DELETE", "/template"}} {
		w = httptest.NewRecorder()
		f.Host().ServeHTTP(w, httptest.NewRequest(tc[0], hostadmin.Prefix+Topic+tc[1], strings.NewReader("{}")))
		if w.Code != http.StatusNotFound {
			t.Error(tc, w.Code)
		}
	}
}
