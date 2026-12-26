//go:build !windows

package main

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/cxz/internal/telemetryconfig"
	"github.com/lesomnus/cxz/internal/telemetrystack"
	"github.com/lesomnus/cxz/internal/transport"
)

// hostTelemetry is how usage is collected. A browser saves it, and it is applied
// by installing the Manager again, which is done on the host.
type hostTelemetry struct {
	root string
	look func(ctx context.Context, manager, owner string) (telemetrystack.Look, error)
}

type usageLimits struct {
	RetentionDays int `json:"retention_days"`
	QueueMiB      int `json:"queue_mib"`
}

type usageCollection struct {
	// The settings on the host, with defaults filled in.
	usageLimits
	Revision string `json:"revision"`
	// Ignored is a telemetry.enabled that asks for no collection. There is none
	// without it, so it does nothing.
	Ignored bool `json:"enabled_ignored,omitempty"`
	// Manager is what the Manager was installed with.
	Manager *usageLimits `json:"manager,omitempty"`
	// Pending is that it was installed with something else than the settings, and
	// so has to be again.
	Pending   bool         `json:"pending"`
	Database  usageService `json:"database"`
	Collector usageService `json:"collector"`
	// WorkspaceRoot and Image are what installing it again has to keep.
	WorkspaceRoot string `json:"workspace_root,omitempty"`
	Image         string `json:"image,omitempty"`
	// Error is why what runs is not known.
	Error string `json:"error,omitempty"`
}

// usageService is a container, and the setting that is in force in it if that
// is known.
type usageService struct {
	State         string `json:"state"`
	RetentionDays int    `json:"retention_days,omitempty"`
	QueueMiB      int    `json:"queue_mib,omitempty"`
}

type usageInput struct {
	usageLimits
	Revision string `json:"revision"`
}

func (h hostTelemetry) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path != hostadmin.Prefix+"telemetry":
		http.NotFound(w, r)
	case !hostadmin.Changes(r):
		hostadmin.Read(func(r *http.Request) (usageCollection, error) { return h.read(r.Context()) })(w, r)
	case r.Method == http.MethodPut:
		hostadmin.Change(1<<10, h.save)(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func limitsOf(c telemetryconfig.Config) usageLimits {
	return usageLimits{c.Days(), c.QueueBytes() >> 20}
}

func (h hostTelemetry) config() (settings.Config, error) {
	cfg, err := settings.Load(h.root)
	if err != nil {
		line, _, _ := strings.Cut(err.Error(), "\n")
		return cfg, hostadmin.Refuse(http.StatusConflict, "the host's settings cannot be read; correct them there with cxz edit: "+line)
	}
	return cfg, nil
}

func (h hostTelemetry) read(ctx context.Context) (usageCollection, error) {
	cfg, err := h.config()
	if err != nil {
		return usageCollection{}, err
	}
	c := cfg.Telemetry
	out := usageCollection{
		usageLimits: limitsOf(c), Revision: usageRevision(c), Ignored: c.Enabled != nil && !*c.Enabled,
		Database: usageService{State: "unknown"}, Collector: usageService{State: "unknown"},
	}
	v, err := transport.Load(h.root)
	if err != nil {
		out.Error = "no Manager is installed by this state directory"
		return out, nil
	}
	out.WorkspaceRoot, out.Image = v.WorkspaceRoot, v.Image
	look, err := h.look(ctx, v.Container, v.Owner)
	if err != nil {
		out.Error = err.Error()
	}
	if look.Database != "" {
		out.Database = usageService{State: look.Database, RetentionDays: look.RetentionDays}
	}
	if look.Collector != "" {
		out.Collector = usageService{State: look.Collector, QueueMiB: look.QueueMiB}
	}
	if look.Manager != nil {
		has := limitsOf(*look.Manager)
		out.Manager, out.Pending = &has, has != out.usageLimits
	}
	return out, nil
}

func usageRevision(c telemetryconfig.Config) string {
	return fmt.Sprintf("%d/%d", c.RetentionDays, c.QueueMiB)
}

func (h hostTelemetry) save(ctx context.Context, v usageInput) (usageCollection, string, error) {
	said, err := h.write(v)
	if err != nil {
		return usageCollection{}, said, err
	}
	out, err := h.read(ctx)
	return out, said, err
}

func (h hostTelemetry) write(v usageInput) (string, error) {
	lock, err := core.Lock(filepath.Join(h.root, "settings.lock"))
	if err != nil {
		return "", hostadmin.Refuse(http.StatusConflict, "the host's settings are being changed by something else; try again")
	}
	defer lock.Close()
	cfg, err := h.config()
	if err != nil {
		return "", err
	}
	if usageRevision(cfg.Telemetry) != v.Revision {
		return "", hostadmin.Refuse(http.StatusConflict, "these settings have changed on the host; look at them again")
	}
	have := limitsOf(cfg.Telemetry)
	if v.RetentionDays < 1 || v.QueueMiB < 1 {
		return "", hostadmin.Refuse(http.StatusUnprocessableEntity, "retention and queue are at least 1")
	}
	// One that is not changed stays a default if it was.
	next := cfg.Telemetry
	if v.RetentionDays != have.RetentionDays {
		next.RetentionDays = v.RetentionDays
	}
	if v.QueueMiB != have.QueueMiB {
		next.QueueMiB = v.QueueMiB
	}
	if err := next.Validate(); err != nil {
		return "", hostadmin.Refuse(http.StatusUnprocessableEntity, err.Error())
	}
	if next == cfg.Telemetry {
		return "usage collection, unchanged", nil
	}
	cfg.Telemetry = next
	if err := settings.Save(h.root, cfg); err != nil {
		return "", err
	}
	return fmt.Sprintf("usage collection: retention %d to %d days, queue %d to %d MiB", have.RetentionDays, v.RetentionDays, have.QueueMiB, v.QueueMiB), nil
}
