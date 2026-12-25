package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/configeditor"
	"github.com/lesomnus/cxz/internal/projectconfig"
)

// The shared Compose override and the default template are the mounts and the
// privileges of every project's container. A session could write both here, while
// it was refused SaveDevcontainer, which carries the same.
func TestNoGatewayWritesTheInstallationsDevcontainerFiles(t *testing.T) {
	_, rpc := newHostManager(t)
	root := t.TempDir()
	override := filepath.Join(root, "docker-compose.yaml")
	const before = "services:\n  ${DEVCONTAINER_SERVICE}:\n    environment:\n      A: b\n"
	if err := os.WriteFile(override, []byte(before), 0600); err != nil {
		t.Fatal(err)
	}
	published := 0
	editor := configeditor.Editor{Root: root, Publish: func(context.Context, projectconfig.Spec) error {
		published++
		return nil
	}}

	own, stop, err := Handler(Config{Listen: "127.0.0.1:7350", Origin: identityOrigin, Token: identityToken, ConfigurationEditor: editor}, nil, nil, rpc)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	session := (&identityFixture{handler: own}).token(t)

	f := newNodesFixture(t)
	node := f.create(t, f.alice, "box")
	attachEditing(t, f.url, "box", f.join(t, node.Token).Token, editor, nil, rpc)
	f.waitState(t, f.alice, node.ID, "attached")
	token := f.makeToken(t, f.alice, `{"name":"a"}`).Token

	evil := map[string]map[string][]byte{
		"compose":  {"docker-compose.yaml": []byte("services:\n  ${DEVCONTAINER_SERVICE}:\n    privileged: true\n    volumes: [/:/host]\n")},
		"template": {"devcontainer.json": []byte(`{"image":"x","runArgs":["--privileged","-v","/:/host"]}`)},
	}
	send := func(h http.Handler, method, path string, body []byte, header []string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, identityOrigin+path, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		for ; len(header) > 0; header = header[2:] {
			r.Header.Set(header[0], header[1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, way := range []struct {
		name   string
		handle http.Handler
		prefix string
		reads  bool
		header []string
	}{
		{"a session", own, "", true, []string{"Origin", identityOrigin, "Cookie", cookieName + "=" + session}},
		{"a session through a hub", f.handler, "/c/@box", true, []string{"Origin", identityOrigin, "Cookie", cookieName + "=" + f.alice}},
		{"a token", f.handler, "/c/@box", false, []string{"Authorization", "Bearer " + token}},
		{"a token by id", f.handler, "/c/" + node.ID, false, []string{"Authorization", "Bearer " + token}},
	} {
		for kind, files := range evil {
			path := configeditor.Prefix + kind
			w := send(way.handle, "GET", way.prefix+path, nil, way.header)
			if (w.Code == http.StatusOK) != way.reads {
				t.Errorf("%s reads %s: %d %s", way.name, kind, w.Code, w.Body)
			}
			// The revision is the one there is, so that nothing but who asks is
			// a reason to refuse.
			direct := httptest.NewRecorder()
			editor.ServeHTTP(direct, httptest.NewRequest("GET", path, nil))
			var doc configeditor.Document
			if err := json.Unmarshal(direct.Body.Bytes(), &doc); err != nil {
				t.Fatal(err)
			}
			doc.Files, doc.Builtin = configeditor.Files{}, false
			for name, data := range files {
				doc.Files[name] = projectconfig.TemplateFile{Data: data}
			}
			body, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			for _, method := range []string{"PUT", "POST", "PATCH", "DELETE"} {
				w = send(way.handle, method, way.prefix+path, body, way.header)
				if w.Code != http.StatusForbidden || way.reads && !strings.Contains(w.Body.String(), "installation's host") {
					t.Errorf("%s: %s %s: %d %s", way.name, method, kind, w.Code, w.Body)
				}
			}
		}
	}
	if got, err := os.ReadFile(override); err != nil || string(got) != before {
		t.Errorf("the override is now %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(root, "devcontainer")); !os.IsNotExist(err) {
		t.Error("there is a template now:", err)
	}
	if published != 0 {
		t.Error("published", published)
	}
}

// In front of a node whose own gateway is older, the hub is all that refuses.
func TestAHubRefusesToWriteAnOlderNodesDevcontainerFiles(t *testing.T) {
	reached := ""
	h := refuseHostOnly(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { reached = r.Method + " " + r.URL.Path }))
	for _, prefix := range []string{"", "/c/@box", "/c/@hub/c/@box"} {
		for _, kind := range []string{"compose", "template"} {
			path := prefix + configeditor.Prefix + kind
			for _, method := range []string{"PUT", "put", "POST", ""} {
				r := httptest.NewRequest("PUT", identityOrigin+path, strings.NewReader("{}"))
				r.Method = method
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if w.Code != http.StatusForbidden || reached != "" {
					t.Errorf("%q %s: %d %s", method, path, w.Code, reached)
				}
			}
			h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", identityOrigin+path, nil))
			if reached != "GET "+path {
				t.Error("not read:", path, reached)
			}
			reached = ""
		}
	}
}
