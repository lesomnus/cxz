//go:build linux

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/lesomnus/cxz/internal/cxzupdate"
	"github.com/lesomnus/cxz/internal/distribution"
	"github.com/lesomnus/cxz/internal/kube"
)

// _agent-ensure KIND installs the selected agent CLI into a project pod's own
// /cxz/tools and prints its path. A Docker project shares the manager's tools
// volume; a pod does not, so it fetches for itself.
func agentEnsure(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: _agent-ensure claude|codex")
	}
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	musl, _ := filepath.Glob("/lib/ld-musl-*.so.1")
	bin, err := distribution.Ensure(context.Background(), "/cxz/tools", args[0], arch, len(musl) > 0)
	if err != nil {
		return err
	}
	fmt.Println(bin)
	return nil
}

// _kube-idle STATE status|prepare|release TX is `_maintenance` with one more
// condition: that nobody runs a command or uses a terminal in this pod, which
// is lost with the pod but not with the runtime.
func kubeIdle(args []string) error {
	if len(args) != 3 {
		return fmt.Errorf("usage: _kube-idle STATE status|prepare|release TRANSACTION")
	}
	if args[1] != "release" {
		busy, err := kube.Execs(cxzupdate.IdlePeriod)
		if err != nil {
			return err
		}
		if busy != "" {
			return json.NewEncoder(os.Stdout).Encode(cxzupdate.Health{Reason: busy})
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	h, err := cxzupdate.Call(ctx, args[0], args[1], args[2])
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(h)
}

func init() {
	kube.Helpers["_agent-ensure"] = agentEnsure
	kube.Helpers["_kube-idle"] = kubeIdle
}
