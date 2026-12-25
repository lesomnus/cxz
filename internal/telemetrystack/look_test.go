package telemetrystack

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/telemetryconfig"
)

// lookDocker answers `docker inspect` from files, and runs what is asked of the
// Manager here, with its state at $STATE.
const lookDocker = `#!/bin/sh
case "$1" in
inspect)
	[ -f "$DIR/$2.json" ] || { echo "Error: No such object: $2" >&2; exit 1; }
	cat "$DIR/$2.json";;
exec)
	shift 2; script=$(printf '%s' "$3" | sed "s#/var/lib/cxz#$STATE#")
	exec sh -c "$script" "$4" "$5";;
*) echo "unexpected $*" >&2; exit 2;;
esac
`

func TestLookTellsWhatRunsFromWhatIsSet(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Manager runs a shell")
	}
	dir, state := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(lookDocker), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DIR", dir)
	t.Setenv("STATE", state)
	owner := strings.Repeat("o", 24)
	container := func(name, owner, project, status, image, hash string) {
		b, _ := json.Marshal([]any{map[string]any{
			"Config": map[string]any{"Image": image, "Labels": map[string]string{"cxz.owner": owner, "cxz.project": project, "cxz.telemetry.config": hash}},
			"State":  map[string]any{"Status": status, "Running": status == "running"},
		}})
		if err := os.WriteFile(filepath.Join(dir, name+".json"), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	prefix := Stack{Owner: owner}.prefix()
	look := func() Look {
		t.Helper()
		v, err := LookAt(t.Context(), "manager", owner)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	container("manager", owner, "", "running", "cxz", "")
	if err := os.Mkdir(filepath.Join(state, "telemetry"), 0700); err != nil {
		t.Fatal(err)
	}
	if v := look(); v != (Look{Database: "missing", Collector: "missing"}) {
		t.Fatalf("nothing is there: %+v", v)
	}

	s := Stack{Owner: owner, Image: "cxz:1", Config: telemetryconfig.Config{RetentionDays: 30, QueueMiB: 16}}
	config := s.CollectorConfig("hunter2")
	if err := os.WriteFile(filepath.Join(state, "telemetry", "collector.yaml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string]any{"preferences.json": s.Config, "schema.json": schemaStamp{1, 30}} {
		if err := core.WriteJSON(filepath.Join(state, "telemetry", name), v); err != nil {
			t.Fatal(err)
		}
	}
	container(prefix+"-db", owner, "telemetry", "running", "clickhouse", "")
	container(prefix+"-collector", owner, "telemetry", "running", s.Image, configHash(s.Image, config))
	v := look()
	if v.Manager == nil || *v.Manager != s.Config || v.Database != "running" || v.RetentionDays != 30 || v.Collector != "running" || v.QueueMiB != 16 {
		t.Fatalf("%+v", v)
	}
	if strings.Contains(fmt.Sprintf("%+v", v), "hunter2") {
		t.Fatal("the database's password came along")
	}

	// The configuration is written before the collector is replaced.
	s.Config.QueueMiB = 32
	if err := os.WriteFile(filepath.Join(state, "telemetry", "collector.yaml"), []byte(s.CollectorConfig("hunter2")), 0600); err != nil {
		t.Fatal(err)
	}
	container(prefix+"-collector", owner, "telemetry", "exited", s.Image, configHash(s.Image, config))
	if v = look(); v.QueueMiB != 0 || v.Collector != "exited" {
		t.Fatalf("%+v", v)
	}

	container(prefix+"-db", "somebody else", "telemetry", "running", "clickhouse", "")
	if _, err := LookAt(t.Context(), "manager", owner); err == nil {
		t.Fatal("looked at another's database")
	}
	container("manager", "somebody else", "", "running", "cxz", "")
	if _, err := LookAt(t.Context(), "manager", owner); err == nil {
		t.Fatal("looked at another's Manager")
	}
}
