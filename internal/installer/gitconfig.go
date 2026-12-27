package installer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/hostgit"
	"github.com/lesomnus/cxz/internal/transport"
)

// SyncGitConfig publishes host settings, then applies them without restarting agents.
func SyncGitConfig(ctx context.Context, root string, out io.Writer, projects ...*api.Project) error {
	if _, err := transport.Load(root); os.IsNotExist(err) {
		return nil
	}
	b, err := hostgit.Snapshot(ctx)
	if err != nil {
		return err
	}
	results, err := PublishGitConfig(ctx, root, b, projects)
	if err != nil {
		return err
	}
	var failures []error
	for i, err := range results {
		if err != nil {
			failures = append(failures, fmt.Errorf("project %s: %w", projects[i].Id, err))
		}
	}
	if len(failures) > 0 {
		return errors.Join(failures...)
	}
	if out != nil {
		fmt.Fprintln(out, "cxz: host Git configuration synced (project provisioning applies it)")
	}
	return nil
}

// PublishGitConfig keeps a snapshot at the Manager, which projects take when they
// are provisioned, and applies it to the given ones. What came of each is at its
// index.
func PublishGitConfig(ctx context.Context, root string, b hostgit.Bundle, projects []*api.Project) ([]error, error) {
	v, err := transport.Load(root)
	if err != nil {
		return nil, err
	}
	c, err := dockerx.Inspect(ctx, v.Container)
	if err != nil {
		return nil, err
	}
	if c.Config.Labels["cxz.owner"] != v.Owner || c.Config.Labels["cxz.role"] != "daemon" {
		return nil, fmt.Errorf("refusing Git config sync to unowned manager")
	}
	data, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	script := `set -eu
umask 077
tmp=$(mktemp /var/lib/cxz/.host-git.XXXXXX)
trap 'rm -f "$tmp"' EXIT
cat > "$tmp"
mv -f "$tmp" /var/lib/cxz/host-git.json`
	if err = dockerx.Input(ctx, bytes.NewReader(data), "exec", "-i", v.Container, "sh", "-c", script); err != nil {
		return nil, fmt.Errorf("could not sync host Git configuration to manager")
	}
	results := make([]error, len(projects))
	for i, p := range projects {
		if _, err = dockerx.Owned(ctx, p.ContainerId, v.Owner, p.Id); err == nil {
			err = hostgit.Inject(ctx, p.ContainerId, p.RemoteUser, b)
		}
		results[i] = err
	}
	return results, nil
}

// SyncHostConfig takes this host's gh credentials and Git settings to the
// Manager and to the given projects. Credentials are a convenience, and gh may
// have none to give, wait for a keychain nobody unlocks, or be too slow: what
// was being done goes on without them, and says so.
func SyncHostConfig(ctx context.Context, root string, out io.Writer, projects ...*api.Project) error {
	if _, err := SyncGitHub(ctx, root, out, projects...); err != nil {
		if err := later(ctx, out, "GitHub credentials were", err, "cxz github sync"); err != nil {
			return err
		}
	}
	return SyncGitConfig(ctx, root, out, projects...)
}

// later says that a step nothing depends on was not done, and how to do it. It
// fails only when the whole operation is being given up.
func later(ctx context.Context, out io.Writer, what string, err error, command string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if out != nil {
		fmt.Fprintf(out, "cxz: warning: this host's %s not copied, and projects keep what they had: %v. Everything else goes on; copy them later with %s.\n", what, err, command)
	}
	return nil
}
