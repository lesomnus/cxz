//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/cxz/internal/telemetryconfig"
	"github.com/lesomnus/cxz/internal/telemetrystack"
)

func TestABrowserSavesUsageCollectionAndAppliesNothing(t *testing.T) {
	root := t.TempDir()
	runs := telemetrystack.Look{Manager: &telemetryconfig.Config{}, Database: "running", RetentionDays: 90, Collector: "running", QueueMiB: 64}
	var failure error
	topics := hostadmin.Topics{"telemetry": hostTelemetry{root, func(_ context.Context, manager, owner string) (telemetrystack.Look, error) {
		if manager != "m" || owner != "o" {
			t.Error(manager, owner)
		}
		return runs, failure
	}}}
	ask := func(method, body string) (int, string, usageCollection) {
		w := httptest.NewRecorder()
		topics.ServeHTTP(w, httptest.NewRequest(method, hostadmin.Prefix+"telemetry", strings.NewReader(body)))
		var v usageCollection
		_ = json.Unmarshal(w.Body.Bytes(), &v)
		return w.Code, w.Body.String() + w.Header().Get(hostadmin.ChangeHeader), v
	}
	put := func(days, queue int, revision string) (int, string, usageCollection) {
		b, _ := json.Marshal(usageInput{usageLimits{days, queue}, revision})
		return ask("PUT", string(b))
	}

	if status, said, v := ask("GET", ""); status != 200 || v.RetentionDays != 90 || v.QueueMiB != 64 || v.Error == "" || v.Collector.State != "unknown" || v.Pending {
		t.Fatal("no installation", status, said)
	}
	if err := os.WriteFile(filepath.Join(root, "installation.json"), []byte(`{"container":"m","owner":"o","workspace_root":"/work","image":"cxz:1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	status, said, v := ask("GET", "")
	if status != 200 || v.Error != "" || v.Pending || v.Manager == nil || *v.Manager != (usageLimits{90, 64}) || v.Database != (usageService{State: "running", RetentionDays: 90}) || v.Collector != (usageService{State: "running", QueueMiB: 64}) {
		t.Fatal(status, said)
	}
	if v.WorkspaceRoot != "/work" || v.Image != "cxz:1" {
		t.Fatal("what to install again with", said)
	}
	old := v.Revision

	status, said, v = put(30, 64, old)
	if status != 200 || !v.Pending || v.RetentionDays != 30 || v.Manager.RetentionDays != 90 || !strings.Contains(said, "retention 90 to 30 days, queue 64 to 64 MiB") {
		t.Fatal(status, said)
	}
	// What was not changed is still whatever the default is.
	if cfg, err := settings.Load(root); err != nil || cfg.Telemetry != (telemetryconfig.Config{RetentionDays: 30}) {
		t.Fatal(cfg.Telemetry, err)
	}
	for _, tc := range []struct {
		days, queue int
		revision    string
		want        int
	}{{31, 64, old, 409}, {0, 64, v.Revision, 422}, {3661, 64, v.Revision, 422}, {30, 1025, v.Revision, 422}, {30, -1, v.Revision, 422}} {
		if status, said, _ := put(tc.days, tc.queue, tc.revision); status != tc.want {
			t.Error(tc, status, said)
		}
	}
	for _, tc := range [][2]string{{"PUT", `{"enabled":false}`}, {"POST", "{}"}, {"DELETE", ""}} {
		if status, _, _ := ask(tc[0], tc[1]); status < 400 || status >= 500 {
			t.Error(tc, status)
		}
	}
	if cfg, _ := settings.Load(root); cfg.Telemetry != (telemetryconfig.Config{RetentionDays: 30}) {
		t.Fatal(cfg.Telemetry)
	}

	// Installed again, while the collector is being replaced.
	runs = telemetrystack.Look{Manager: &telemetryconfig.Config{RetentionDays: 30}, Database: "running", RetentionDays: 90, Collector: "exited"}
	if _, said, v = ask("GET", ""); v.Pending || v.Database.RetentionDays != 90 || v.Collector != (usageService{State: "exited"}) {
		t.Fatal(said)
	}
	runs, failure = telemetrystack.Look{}, errors.New("docker is away")
	if status, said, v = ask("GET", ""); status != 200 || v.Error != "docker is away" || v.Pending || v.RetentionDays != 30 {
		t.Fatal(status, said)
	}

	if err := os.WriteFile(filepath.Join(root, settings.Filename), []byte(`{"telemetry":{"enabled":false}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, said, v = ask("GET", ""); !v.Ignored {
		t.Fatal(said)
	}
}
