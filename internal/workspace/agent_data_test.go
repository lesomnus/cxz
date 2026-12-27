package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Projects keep their state in the Manager's volume; only old ones have one of
// their own. The agent data of either is read where it is.
func TestAgentDataIsReadFromWhereTheProjectKeepsIt(t *testing.T) {
	bin, log := t.TempDir(), filepath.Join(t.TempDir(), "log")
	t.Setenv("CXZ_TEST_DOCKER_LOG", log)
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$CXZ_TEST_DOCKER_LOG"
case "$1 $2 $3" in
 "volume inspect manager"|"volume inspect tools") printf '[{"Labels":{"cxz.owner":"` + strings.Repeat("o", 24) + `"}}]\n' ;;
 "volume "*) echo "Error response from daemon: get $3: no such volume" >&2; exit 1 ;;
 "run "*) cat >/dev/null; printf '{"path":"","location":"/cxz/state/x","directory":true}\n' ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	m := kubeManager(t, nil)
	m.StateVolume, m.ToolsVolume, m.Image = "manager", "tools", "image"
	p := &Project{ID: "p1", Sessions: []*api.Session{{Id: "s1", CreateId: "made", Agent: "claude", Account: "work"}}}
	if err := m.save(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	request := &api.MemoryRequest{SessionId: "s1"}
	if _, err := m.Memory(t.Context(), request); status.Code(err) != codes.Unimplemented {
		t.Fatal("a pod's volume was looked for in Docker", err)
	}
	m.kube = nil
	out, err := m.Memory(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out.Data), "volume:manager/") {
		t.Fatal(string(out.Data))
	}
	if b, _ := os.ReadFile(log); !strings.Contains(string(b), "source=manager,target=/cxz/state,volume-subpath=") {
		t.Fatal(string(b))
	}
}
