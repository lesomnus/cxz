//go:build !windows

package main

import (
	"context"
	"net/http"
	"strings"

	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/installer"
)

// hostRelay is the relay that cxz's own clients reach this installation by. A
// browser starts and stops the one that `cxz expose up` made. Where it listens
// and whom it lets in is decided on the host: both come with a certificate that
// is written there.
type hostRelay struct {
	root        string
	look        func(context.Context, string) (installer.RelayState, error)
	start, stop func(context.Context, string) error
}

func (h hostRelay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method + " " + strings.TrimPrefix(r.URL.Path, hostadmin.Prefix+"relay") {
	case "GET ":
		hostadmin.Read(func(r *http.Request) (installer.RelayState, error) { return h.look(r.Context(), h.root) })(w, r)
	case "POST /start":
		hostadmin.Change(64, h.change(h.start, "started the relay"))(w, r)
	case "POST /stop":
		hostadmin.Change(64, h.change(h.stop, "stopped the relay"))(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (h hostRelay) change(run func(context.Context, string) error, said string) func(context.Context, struct{}) (installer.RelayState, string, error) {
	return func(ctx context.Context, _ struct{}) (installer.RelayState, string, error) {
		if err := run(ctx, h.root); err != nil {
			return installer.RelayState{}, "", hostadmin.Refuse(http.StatusConflict, hostadmin.Plain(err))
		}
		out, err := h.look(ctx, h.root)
		return out, said, err
	}
}
