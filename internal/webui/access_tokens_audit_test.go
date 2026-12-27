package webui

import (
	"net/http"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/hostaudit"
	"github.com/lesomnus/cxz/internal/hubstore"
)

// What a program was refused to change of a host is kept as what a browser was.
func TestAHostChangeRefusedToAnAccessTokenIsKept(t *testing.T) {
	state := t.TempDir()
	dir, err := hostaudit.Prepare(state)
	if err != nil {
		t.Fatal(err)
	}
	f := newNodesFixture(t, func(c *Config) { c.Audit = hostaudit.Open(dir) })
	said := captureLogs(t)
	token := f.makeToken(t, f.root, `{"name":"ci"}`)
	wrong := hubstore.AccessTokenPrefix + strings.Repeat("x", 43)
	asked := []struct {
		method, path, token string
	}{
		{http.MethodPut, hostThing, token.Token},
		{http.MethodPost, "/c/@box" + hostThing, token.Token},
		{http.MethodGet, hostThing, token.Token}, // reads change nothing
		{http.MethodGet, hostadmin.Prefix, token.Token},
		{http.MethodPut, hostThing, wrong}, // nobody's
	}
	for _, v := range asked {
		w := f.program(t.Context(), v.method, v.path, v.token)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "use the browser") {
			t.Errorf("%s %s: %d %s", v.method, v.path, w.Code, w.Body)
		}
	}
	kept, err := hostaudit.Read(state, 100)
	if err != nil || len(kept) != 2 {
		t.Fatal(kept, err)
	}
	if e := kept[0]; e.At != "this installation" || !strings.Contains(e.Who, "access token "+token.ID+" of user ") || e.Method != http.MethodPut || e.Path != hostThing || e.Status != http.StatusForbidden || e.What != "" {
		t.Error(e)
	}
	if e := kept[1]; e.At != "connection @box" || e.Path != hostThing {
		t.Error(e)
	}
	if text := said.String(); strings.Contains(text, hubstore.AccessTokenPrefix) || strings.Count(text, "host change at") != 2 {
		t.Error(text)
	}
}
