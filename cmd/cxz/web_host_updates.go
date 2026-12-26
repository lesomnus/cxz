//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/lesomnus/cxz/internal/hostadmin"
)

// hostUpdates is whether the installation updates itself. A browser pauses and
// resumes that and nothing more: which version runs, now or at all, is decided
// on the host.
type hostUpdates struct {
	root string
	// command is `cxz self-update ACTION --server`.
	command func(ctx context.Context, root, action string) ([]byte, error)
}

type updatePolicy struct {
	Enabled bool   `json:"enabled"`
	Channel string `json:"channel"`
	// Pinned is the version that is kept, with which nothing updates.
	Pinned string `json:"pinned,omitempty"`
	// Held is an installation made never to update, whatever Enabled is.
	Held bool `json:"held_by_environment,omitempty"`
	// State is what came of the last look at the channel.
	State struct {
		State     string    `json:"state,omitempty"`
		Reason    string    `json:"reason,omitempty"`
		CheckedAt time.Time `json:"checked_at,omitzero"`
	} `json:"update"`
}

type updateInput struct {
	Enabled *bool `json:"enabled"`
}

func (h hostUpdates) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path != hostadmin.Prefix+"updates":
		http.NotFound(w, r)
	case !hostadmin.Changes(r):
		hostadmin.Read(func(r *http.Request) (updatePolicy, error) { return h.run(r.Context(), "status") })(w, r)
	case r.Method == http.MethodPut:
		hostadmin.Change(256, h.set)(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h hostUpdates) set(ctx context.Context, v updateInput) (updatePolicy, string, error) {
	if v.Enabled == nil {
		return updatePolicy{}, "", hostadmin.Refuse(http.StatusBadRequest, "enabled is required")
	}
	action, said := "disable", "automatic updates off"
	if *v.Enabled {
		action, said = "enable", "automatic updates on"
		have, err := h.run(ctx, "status")
		if err != nil {
			return have, "", err
		}
		if have.Pinned != "" {
			return have, "", hostadmin.Refuse(http.StatusConflict, "this installation is pinned to "+have.Pinned+"; unpin it on the host with cxz use --unpin")
		}
	}
	out, err := h.run(ctx, action)
	return out, said, err
}

func (h hostUpdates) run(ctx context.Context, action string) (updatePolicy, error) {
	var out updatePolicy
	data, err := h.command(ctx, h.root, action)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(data, &out)
}
