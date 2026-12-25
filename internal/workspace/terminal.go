package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lesomnus/cxz/internal/containerterm"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/kube"
	"github.com/lesomnus/cxz/internal/transport"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// kubeTerminal hangs up the shell in the pod when the terminal is closed from
// this side; closing it only ends the process that carried it. A shell that
// exited by itself has nothing left to tell.
type kubeTerminal struct {
	containerterm.Terminal
	exited atomic.Bool
	once   sync.Once
	hangup func()
}

func (t *kubeTerminal) Read(b []byte) (int, error) {
	n, err := t.Terminal.Read(b)
	if err != nil && !errors.Is(err, os.ErrClosed) {
		t.exited.Store(true)
	}
	return n, err
}

func (t *kubeTerminal) Close() error {
	t.once.Do(func() {
		if !t.exited.Load() {
			go t.hangup()
		}
	})
	return t.Terminal.Close()
}

func (m *Manager) OpenTerminal(ctx context.Context, project string, columns, rows int) (containerterm.Terminal, error) {
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	p, err := m.resolve(check, project)
	if err != nil {
		return nil, err
	}
	if p.ContainerID == "" || p.RemoteUser == "" || p.RemoteWorkspace == "" {
		return nil, status.Error(codes.FailedPrecondition, "project container unavailable; start the project")
	}
	if m.kube != nil {
		// The same rule as a Docker project's terminal: not for remote callers.
		if err = transport.LocalOnly(ctx, "container terminal"); err != nil {
			return nil, err
		}
		// Opening a terminal is asking for the project.
		if err = m.kubeWake(ctx, p); err != nil {
			return nil, err
		}
		check, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if _, err = m.kubeAddress(check, p); err != nil {
			return nil, status.Error(codes.FailedPrecondition, "project is stopped; start the project")
		}
		id := core.ID()
		args := append([]string{"-it", "--user", p.RemoteUser, "--workdir", p.RemoteWorkspace, "--env", "TERM=xterm-256color", "--env", kube.ExecIDVar + "=" + id, p.ContainerID}, containerterm.LoginShell()...)
		terminal, err := containerterm.StartPTY(m.containerCommand(ctx, args...), columns, rows)
		if err != nil {
			return nil, err
		}
		return &kubeTerminal{Terminal: terminal, hangup: func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := m.kube.Hangup(ctx, p.ContainerID, id); err != nil {
				fmt.Fprintln(os.Stderr, "closing a project terminal:", err)
			}
		}}, nil
	}
	c, err := dockerx.Owned(check, p.ContainerID, m.Owner, p.storageID())
	if err != nil {
		return nil, err
	}
	if !c.State.Running {
		return nil, status.Error(codes.FailedPrecondition, "project is stopped; start the project")
	}
	view := projectView(p)
	view.ContainerId = c.ID
	return containerterm.OpenPTY(ctx, view, columns, rows)
}
