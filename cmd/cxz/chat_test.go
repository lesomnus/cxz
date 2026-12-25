package main

import (
	"context"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/multiclient"
	"github.com/lesomnus/xli/xlitest"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestChatRefusals(t *testing.T) {
	forEachRoot(t, func(t *testing.T, newRoot rootFunc) {
		state := remoteState(t)
		for want, args := range map[string][]string{
			"needs a terminal":  {"chat", "lamp"},
			"must not be empty": {"chat", ""},
			"starts at 1":       {"chat", "--at", "0", "lamp"},
			"SESSION":           {"chat"},
			"at":                {"chat", "--at", "soon", "lamp"},
		} {
			if got := xlitest.Run(t, newRoot(state), args...); got.Err == nil || !strings.Contains(got.Err.Error(), want) {
				t.Errorf("%v: %v", args, got.Err)
			}
		}
	})
}

// answers is which session each connection has under the name asked for. One
// that is not listed cannot be reached.
type answers map[string]string

func (a answers) Get(_ context.Context, r *api.SessionRef, _ ...grpc.CallOption) (*api.Session, error) {
	connection, _ := multiclient.Split(r.Id)
	id, ok := a[connection]
	switch {
	case !ok:
		return nil, status.Error(codes.Unavailable, "off")
	case id == "":
		return nil, status.Error(codes.NotFound, "Session not found")
	}
	return &api.Session{Id: multiclient.Scope(connection, id)}, nil
}
func (a answers) ConnectionError(ref string) string {
	connection, _ := multiclient.Split(ref)
	if _, ok := a[connection]; !ok {
		return connection + ": it is off"
	}
	return ""
}

func TestLocatingABareName(t *testing.T) {
	names := []string{"home", "lab", "work"}
	for name, tc := range map[string]struct {
		have     answers
		id, fail string
	}{
		"the default decides alone":        {have: answers{"home": "1", "lab": "2", "work": "3"}, id: "home::1"},
		"only another has it":              {have: answers{"home": "", "lab": "", "work": "3"}, id: "work::3"},
		"another has it, the default off":  {have: answers{"lab": "", "work": "3"}, id: "work::3"},
		"several others":                   {have: answers{"home": "", "lab": "2", "work": "3"}, fail: `session "lamp" is ambiguous; name one of lab::lamp, work::lamp`},
		"one installation, two ways there": {have: answers{"home": "", "lab": "2", "work": "2"}, id: "lab::2"},
		"nobody":                           {have: answers{"home": "", "lab": "", "work": ""}, fail: `no session "lamp"; list them with cxz session ls`},
		"nobody who could be asked":        {have: answers{"home": "", "lab": ""}, fail: "not asked:\n  work: it is off"},
	} {
		id, err := locateSession(t.Context(), tc.have, "home", names, "lamp")
		if tc.fail == "" && (err != nil || id != tc.id) || tc.fail != "" && (err == nil || !strings.Contains(err.Error(), tc.fail)) {
			t.Errorf("%s: %q %v", name, id, err)
		}
	}
}

func TestChatCompletesSessions(t *testing.T) {
	forEachRoot(t, func(t *testing.T, newRoot rootFunc) {
		if got := xlitest.Complete(t, newRoot(remoteState(t)), "chat --at 3 "); got.Err != nil || !got.Has("lamp") {
			t.Fatalf("%+v", got)
		}
	})
}
