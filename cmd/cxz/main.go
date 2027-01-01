package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/lesomnus/cxz/internal/cxzupdate"
	"github.com/lesomnus/cxz/internal/kube"
	"github.com/lesomnus/cxz/internal/sessionstore"
	"github.com/lesomnus/cxz/internal/versionpin"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
)

type displayedError struct{ error }

func (e *displayedError) Unwrap() error { return e.error }

// exitError is a failure that says more by what the process exits with than that
// there was one.
type exitError struct {
	error
	code int
}

func (e *exitError) Unwrap() error { return e.error }

func main() {
	if len(os.Args) > 1 {
		if helper, ok := kube.Helpers[os.Args[1]]; ok {
			if err := helper(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		}
	}
	if err := run(); err != nil {
		var shown *displayedError
		if !errors.As(err, &shown) {
			fmt.Fprintln(os.Stderr, err)
		}
		var exit *exitError
		if errors.As(err, &exit) {
			os.Exit(exit.code)
		}
		os.Exit(1)
	}
}

func defaultState() (string, error) {
	if state := os.Getenv("CXZ_STATE"); state != "" {
		return state, nil
	}
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, "cxz"), nil
}

func run() error {
	cxzupdate.Revision = buildRevision
	cxzupdate.Version = version
	sessionstore.Version = cmp.Or(version, cxzupdate.Current().Revision, "of an unknown version")
	if len(os.Args) == 2 && os.Args[1] == "_use-capabilities" {
		fmt.Println(`{"channels":1}`)
		return nil
	}
	if handled, e := useInternal(os.Args[1:]); handled {
		return e
	}
	if handled, err := updateInternal(os.Args[1:]); handled {
		return err
	}
	if len(os.Args) == 2 && os.Args[1] == "_build-info" {
		return json.NewEncoder(os.Stdout).Encode(cxzupdate.Current())
	}
	state, err := defaultState()
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	err = newRoot(state).Run(ctx, os.Args[1:])
	var pinned *versionpin.Restart
	if errors.As(err, &pinned) {
		cancel()
		return restartPinnedFrontend(pinned.Executable)
	}
	var restart *cxzupdate.Restart
	if errors.As(err, &restart) {
		cancel()
		err = restartFrontend(restart)
		var refused *notApplied
		if !errors.As(err, &refused) {
			return err
		}
		// An update that cannot be installed is no reason not to have the
		// conversation: this process still can.
		fmt.Fprintln(os.Stderr, "cxz: the downloaded update was not applied:", refused)
		ctx, cancel := signal.NotifyContext(cxzupdate.KeepCurrent(context.Background()), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		err = newRoot(state).Run(ctx, os.Args[1:])
		if errors.As(err, &pinned) {
			cancel()
			return restartPinnedFrontend(pinned.Executable)
		}
	}
	return err
}
