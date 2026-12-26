package modeldefault

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/settings"
)

func TestSetChangesOneAgent(t *testing.T) {
	root := t.TempDir()
	if d, err := Load(root); err != nil || len(d) != 0 {
		t.Fatal(d, err)
	}
	for _, v := range [][2]string{{"claude", "opus"}, {"codex", "gpt-6"}, {"claude", "sonnet"}} {
		if _, err := Set(root, v[0], v[1]); err != nil {
			t.Fatal(err)
		}
	}
	d, err := Load(root)
	if err != nil || d["claude"] != "sonnet" || d["codex"] != "gpt-6" {
		t.Fatal(d, err)
	}
	if _, err = Set(root, "claude", ""); err != nil {
		t.Fatal(err)
	}
	if d, err = Load(root); err != nil || len(d) != 1 || len(d.Reply().Items) != 1 {
		t.Fatal("taking one away:", d, err)
	}
	for _, v := range [][2]string{{"other", "m"}, {"", "m"}, {"codex", "two words"}, {"codex", "-flag"}, {"codex", strings.Repeat("m", 201)}} {
		if _, err := Set(root, v[0], v[1]); status.Code(err) != codes.InvalidArgument {
			t.Fatal(v, err)
		}
	}
}

func TestADamagedFileIsReportedAndKept(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, Filename)
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Set(root, "claude", "opus"); err == nil {
		t.Fatal("saved over it")
	}
	if b, _ := os.ReadFile(path); string(b) != "{" {
		t.Fatal(string(b))
	}
}

type client struct {
	err   error
	calls int
}

func (c *client) GetModelDefaults(context.Context, *api.Empty, ...grpc.CallOption) (*api.ModelDefaults, error) {
	c.calls++
	return Defaults{"codex": "gpt-6"}.Reply(), c.err
}

func TestForPrefersTheClientsOwn(t *testing.T) {
	c := &client{}
	own := settings.With(t.Context(), settings.Config{CodexModel: "mine"})
	if model, err := For(own, c, "codex"); err != nil || model != "mine" || c.calls != 0 {
		t.Fatal(model, err, c.calls)
	}
	if model, err := For(own, c, "claude"); err != nil || model != "" || c.calls != 1 {
		t.Fatal(model, err, c.calls)
	}
	if model, err := For(t.Context(), c, "codex"); err != nil || model != "gpt-6" {
		t.Fatal(model, err)
	}
	for _, code := range []codes.Code{codes.Unimplemented, codes.FailedPrecondition} {
		if model, err := For(t.Context(), &client{err: status.Error(code, "")}, "codex"); err != nil || model != "" {
			t.Fatal(code, model, err)
		}
	}
	// Not knowing it is not having none: the session would start with another model.
	if _, err := For(t.Context(), &client{err: status.Error(codes.Unavailable, "gone")}, "codex"); err == nil {
		t.Fatal("an unread default was taken for none")
	}
}
