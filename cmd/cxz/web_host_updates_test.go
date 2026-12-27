//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/hostadmin"
)

func TestABrowserPausesUpdatesAndAppliesNone(t *testing.T) {
	root := t.TempDir()
	var actions []string
	pinned := false
	topics := hostadmin.Topics{"updates": hostUpdates{root: root, command: func(ctx context.Context, at, action string) ([]byte, error) {
		if at != root {
			t.Error(at)
		}
		if action != "status" {
			actions = append(actions, action)
		}
		if pinned {
			return []byte(`{"enabled":false,"channel":"stable","pinned":"v1.2.3"}`), nil
		}
		return localUpdateCommand(ctx, root, action)
	}}}
	ask := func(method, path, body string) (int, string, updatePolicy) {
		w := httptest.NewRecorder()
		topics.ServeHTTP(w, httptest.NewRequest(method, hostadmin.Prefix+"updates"+path, strings.NewReader(body)))
		var v updatePolicy
		_ = json.Unmarshal(w.Body.Bytes(), &v)
		return w.Code, w.Body.String() + w.Header().Get(hostadmin.ChangeHeader), v
	}
	if status, said, v := ask("GET", "", ""); status != 200 || !v.Enabled || v.Channel == "" || v.Held {
		t.Fatal(status, said)
	}
	if status, said, v := ask("PUT", "", `{"enabled":false}`); status != 200 || v.Enabled || !strings.Contains(said, "automatic updates off") {
		t.Fatal(status, said)
	}
	if _, _, v := ask("GET", "", ""); v.Enabled {
		t.Fatal("it did not stay off")
	}
	if status, said, v := ask("PUT", "", `{"enabled":true}`); status != 200 || !v.Enabled {
		t.Fatal(status, said)
	}
	was := slices.Clone(actions)
	for _, tc := range [][3]string{{"PUT", "", "{}"}, {"PUT", "", `{"enabled":true,"channel":"edge"}`}, {"PUT", "", `{"version":"v1"}`}, {"POST", "/apply", "{}"}, {"POST", "/check", "{}"}, {"POST", "", "{}"}} {
		if status, _, _ := ask(tc[0], tc[1], tc[2]); status < 400 || status >= 500 {
			t.Error(tc, status)
		}
	}
	pinned = true
	if status, said, _ := ask("PUT", "", `{"enabled":true}`); status != 409 || !strings.Contains(said, "v1.2.3") {
		t.Fatal(status, said)
	}
	if !slices.Equal(actions, was) || !slices.Equal(was, []string{"disable", "enable"}) {
		t.Fatal(actions)
	}
	pinned = false
	t.Setenv("CXZ_AUTO_UPDATE", "false")
	if _, said, v := ask("GET", "", ""); !v.Held {
		t.Fatal(said)
	}
}

func TestTheHostSaysWhoStartsItsUpdates(t *testing.T) {
	root, attached := t.TempDir(), ""
	topics := hostadmin.Topics{"updates": hostUpdates{root: root, command: localUpdateCommand, attached: func(string) (string, error) { return attached, nil }}}
	ask := func(method, body string) (int, string, updatePolicy) {
		w := httptest.NewRecorder()
		topics.ServeHTTP(w, httptest.NewRequest(method, hostadmin.Prefix+"updates", strings.NewReader(body)))
		var v updatePolicy
		_ = json.Unmarshal(w.Body.Bytes(), &v)
		return w.Code, w.Body.String() + w.Header().Get(hostadmin.ChangeHeader), v
	}
	if status, said, v := ask("GET", ""); status != 200 || v.Mode != "self" || !v.Enabled || v.Hub != "" || v.Attached != "" {
		t.Fatal(status, said)
	}
	if status, said, _ := ask("PUT", `{"mode":"hub"}`); status != 409 || !strings.Contains(said, "attached to no hub") {
		t.Fatal(status, said)
	}
	attached = "https://hub.example"
	if _, said, v := ask("GET", ""); v.Mode != "self" || v.Attached != attached {
		t.Fatal("being attached changed it", said)
	}
	if status, said, v := ask("PUT", `{"mode":"hub"}`); status != 200 || v.Mode != "hub" || v.Hub != attached || v.Enabled || !strings.Contains(said, "started from the hub https://hub.example") {
		t.Fatal(status, said)
	}
	for _, body := range []string{`{"mode":"always"}`, `{"mode":"self","enabled":true}`, `{"mode":"hub","hub":"https://evil.example"}`, `{"mode":"hub=https://evil.example"}`} {
		if status, said, _ := ask("PUT", body); status != 400 {
			t.Error(body, status, said)
		}
	}
	if status, said, v := ask("PUT", `{"mode":"manual"}`); status != 200 || v.Mode != "manual" || v.Hub != "" || v.Enabled || !strings.Contains(said, "by hand only") {
		t.Fatal(status, said)
	}
	if status, said, v := ask("PUT", `{"mode":"self"}`); status != 200 || v.Mode != "self" || !v.Enabled {
		t.Fatal(status, said)
	}
	// What a Manager from before this answers.
	old := hostUpdates{root: root, attached: func(string) (string, error) { return attached, nil }, command: func(_ context.Context, _, action string) ([]byte, error) {
		if action != "status" {
			t.Error(action)
		}
		return []byte(`{"enabled":true,"channel":"stable"}`), nil
	}}
	topics["updates"] = old
	if status, said, _ := ask("PUT", `{"mode":"hub"}`); status != 409 || !strings.Contains(said, "too old") {
		t.Fatal(status, said)
	}
}
