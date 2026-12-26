package installer

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/core"
)

// busyInstallDocker is an engine on which `install --recreate` works and the
// network service lock is held by the manager it just started.
func busyInstallDocker(t *testing.T, root string) {
	t.Helper()
	bin := t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("DOCKER_HOST", "")
	// Nothing of this machine's own configuration is read.
	t.Setenv("HOME", bin)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, name := range []string{"GH_CONFIG_DIR", "XDG_CONFIG_HOME", "GH_TOKEN", "GITHUB_TOKEN", "GH_HOST"} {
		t.Setenv(name, "")
	}
	script := `#!/bin/sh
case "$*" in
 *cxz.role=network-lock*) exit 73;;
 "inspect manager") printf '[{"Id":"manager","Config":{"Image":"fixture:new","Labels":{"cxz.owner":"%s","cxz.role":"daemon"}},"State":{"Running":true},"Mounts":[{"Type":"volume","Name":"fixture-state","Destination":"/var/lib/cxz"}]}]' "$WEB_TEST_OWNER";;
 "inspect manager-web") printf '[{"Id":"web","Config":{"Image":"%s","Labels":{"cxz.owner":"%s","cxz.role":"web"}},"State":{"Running":true}}]' "$WEB_TEST_IMAGE" "$WEB_TEST_OWNER";;
 inspect*) echo "Error: No such object: $2" >&2; exit 1;;
 "volume inspect"*) printf '[{"Labels":{"cxz.owner":"%s"}}]' "$WEB_TEST_OWNER";;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
}

// The new manager moves the gateway by itself, and holds the lock meanwhile.
// That is not the install failing. See cxz#457.
func TestRecreateSucceedsWhileTheManagerHoldsTheNetworkLock(t *testing.T) {
	for _, tc := range []struct {
		name, image string
		warned      bool
	}{
		{"still on the previous image", "fixture:old", true},
		{"already moved", "fixture:new", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, c, root := webFixture(t)
			v.Owner, v.ToolsVolume = core.ID(), "fixture-tools"
			t.Setenv("WEB_TEST_OWNER", v.Owner)
			busyInstallDocker(t, root)
			t.Setenv("WEB_TEST_IMAGE", tc.image)
			for name, value := range map[string]any{"installation.json": v, "web-installation.json": c} {
				if err := core.WriteJSON(filepath.Join(root, name), value); err != nil {
					t.Fatal(err)
				}
			}
			var out bytes.Buffer
			if err := Install(t.Context(), root, root, "fixture:new", true, &out); err != nil {
				t.Fatalf("%v\n%s", err, out.String())
			}
			warned := strings.Contains(out.String(), "warning") && strings.Contains(out.String(), "cxz web status") && strings.Contains(out.String(), "cxz web up")
			if warned != tc.warned || strings.Contains(out.String(), "expose") {
				t.Fatal(out.String())
			}
		})
	}
}
