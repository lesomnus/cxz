package cxzupdate

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A downloaded release is offered to the next conversation, unless something
// says it must not be applied.
func TestStaged(t *testing.T) {
	previous := Revision
	Revision = strings.Repeat("a", 40)
	t.Cleanup(func() { Revision = previous })

	for _, tc := range []struct {
		name   string
		want   bool
		change func(t *testing.T, root string, s *State, ctx *context.Context)
	}{
		{"staged", true, func(*testing.T, string, *State, *context.Context) {}},
		{"nothing downloaded", false, func(t *testing.T, root string, _ *State, _ *context.Context) {
			if e := os.RemoveAll(filepath.Join(root, "cxz")); e != nil {
				t.Fatal(e)
			}
		}},
		{"updates turned off", false, func(t *testing.T, root string, _ *State, _ *context.Context) {
			if e := SetPolicy(root, false); e != nil {
				t.Fatal(e)
			}
		}},
		{"not a successor", false, func(_ *testing.T, _ string, s *State, _ *context.Context) { s.Release.Ancestors = nil }},
		{"failed just now", false, func(_ *testing.T, _ string, s *State, _ *context.Context) {
			s.FailedRevision, s.FailedAt = s.Release.Revision, time.Now()
		}},
		{"started by a replacement", false, func(t *testing.T, _ string, _ *State, _ *context.Context) {
			t.Setenv("CXZ_FRONTEND_SLOT", "1")
		}},
		{"refused in this run", false, func(_ *testing.T, _ string, _ *State, ctx *context.Context) { *ctx = KeepCurrent(*ctx) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CXZ_FRONTEND_SLOT", "")
			root := t.TempDir()
			ctx := WithClient(t.Context(), root)
			r := Release{Revision: strings.Repeat("b", 40), Ancestors: []string{Revision}, Sequence: 2, Protocol: Protocol, Schema: Schema}
			path := Path(filepath.Join(root, "cxz"), r, Current().Platform)
			if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
				t.Fatal(e)
			}
			if e := os.WriteFile(path, nil, 0700); e != nil {
				t.Fatal(e)
			}
			s := State{State: "staged", Release: &r}
			tc.change(t, root, &s, &ctx)
			if e := Save(root, s); e != nil {
				t.Fatal(e)
			}
			got := Staged(ctx)
			if (got != nil) != tc.want {
				t.Fatal(got)
			}
			if got != nil && (got.Candidate != path || got.Release.Revision != r.Revision) {
				t.Fatal(got)
			}
		})
	}
}
