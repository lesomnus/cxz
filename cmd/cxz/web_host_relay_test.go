//go:build !windows

package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/installer"
)

func TestABrowserStartsAndStopsTheRelay(t *testing.T) {
	state, asked := "running", ""
	set := func(to string) func(context.Context, string) error {
		return func(_ context.Context, root string) error {
			asked += root + " " + to + ";"
			if to == "running" && state == "gone" {
				return errors.New("no relay is set up; run cxz expose up")
			}
			state = to
			return nil
		}
	}
	topics := hostadmin.Topics{"relay": hostRelay{"/state", func(context.Context, string) (installer.RelayState, error) {
		return installer.RelayState{State: state, Listen: "0.0.0.0:7349"}, nil
	}, set("running"), set("exited")}}
	ask := func(method, path, body string) (int, string) {
		w := httptest.NewRecorder()
		topics.ServeHTTP(w, httptest.NewRequest(method, hostadmin.Prefix+"relay"+path, strings.NewReader(body)))
		return w.Code, w.Body.String() + w.Header().Get(hostadmin.ChangeHeader)
	}
	if status, said := ask("POST", "/stop", "{}"); status != 200 || !strings.Contains(said, `"state":"exited"`) || !strings.Contains(said, "stopped the relay") {
		t.Fatal(status, said)
	}
	if status, said := ask("POST", "/start", "{}"); status != 200 || !strings.Contains(said, `"state":"running"`) {
		t.Fatal(status, said)
	}
	state = "gone"
	if status, said := ask("POST", "/start", "{}"); status != 409 || !strings.Contains(said, "cxz expose up") {
		t.Fatal(status, said)
	}
	was := asked
	// It takes no address, and there is nothing here that issues or revokes.
	for _, tc := range [][3]string{{"POST", "/start", `{"listen":"0.0.0.0:1"}`}, {"POST", "/sign", "{}"}, {"POST", "/revoke", "{}"}, {"PUT", "", "{}"}, {"GET", "/stop", ""}} {
		if status, _ := ask(tc[0], tc[1], tc[2]); status != 400 && status != 404 {
			t.Error(tc, status)
		}
	}
	if asked != was || !strings.HasPrefix(asked, "/state exited;/state running;") {
		t.Fatal(asked)
	}
}
