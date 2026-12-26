package networkservices

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/dockerx"
)

const LockFile = "network-services.lock"

// ErrBusy is a lock that was not had in time: somebody else holds it, or Docker
// did not start the holder. Nothing was changed.
var ErrBusy = errors.New("network services are busy")

const lockBusyStatus = 73

// The manager holds the lock while it replaces the gateway and then the relay,
// and for each it may stop one container, start another, probe it for 20 seconds
// and put the old one back. A caller waits as long as that can take.
var (
	lockWait = 90 * time.Second
	// startWait is what a stalled Docker has on top of that to start the holder.
	startWait = 30 * time.Second
	// removeWait is how long to look for a holder Docker may still be creating.
	removeWait = 15 * time.Second
)

// removeHolder takes away a holder whose client is gone. Killing `docker run`
// does not take back a request Docker is still working on, so a container that
// is not there yet can appear after the first look.
func removeHolder(holder string, appearing bool) {
	ctx, stop := context.WithTimeout(context.Background(), removeWait)
	defer stop()
	for {
		// `rm -f` succeeds for a container that is not there; ask first.
		if _, err := dockerx.Inspect(ctx, holder); err == nil {
			if _, err = dockerx.Run(ctx, "rm", "-f", holder); err == nil {
				return
			}
		} else if !appearing && dockerx.Missing(err) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// sweepHolders removes holders that were created and never started, which
// nothing else would: --rm only covers one that ran. One made a moment ago may
// be another client's, about to start.
func sweepHolders(ctx context.Context, owner string) {
	ctx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	found, err := dockerx.List(ctx, "label=cxz.owner="+owner, "label=cxz.role=network-lock", "status=created")
	if err != nil {
		return
	}
	for _, v := range found {
		if v.Config.Labels["cxz.owner"] == owner && v.Config.Labels["cxz.role"] == "network-lock" && v.State.Status == "created" && !v.Created.IsZero() && time.Since(v.Created) > 10*time.Minute {
			_, _ = dockerx.Run(ctx, "rm", "-f", v.ID)
		}
	}
}

func manager(ctx context.Context, name, owner string) (dockerx.Container, error) {
	v, err := dockerx.Owned(ctx, name, owner, "")
	if err == nil && (v.Config.Labels["cxz.role"] != "daemon" || v.Config.Image == "") {
		err = fmt.Errorf("invalid manager identity")
	}
	return v, err
}

// LockHost shares the manager-volume lock with automatic reconciliation. The
// short-lived holder has no Docker socket or host directory mounts, and exits
// when its stdin closes (including if the calling frontend dies). A manager
// replacement cannot release it prematurely. Host install.lock is never opened
// by a container process.
func LockHost(ctx context.Context, name, owner string) (context.Context, func(), error) {
	v, err := manager(ctx, name, owner)
	if err != nil {
		return nil, nil, err
	}
	volume := ""
	for _, mount := range v.Mounts {
		if mount.Destination == "/var/lib/cxz" && mount.Type == "volume" {
			volume = mount.Name
		}
	}
	if volume == "" {
		return nil, nil, fmt.Errorf("manager has no named state volume")
	}
	sweepHolders(ctx, owner)
	holder := "cxz-network-lock-" + core.ID()
	command := fmt.Sprintf(`exec flock -w %d -E %d /state/`, int(lockWait/time.Second), lockBusyStatus) + LockFile + ` sh -c 'if [ -f /state/network-services/web.json ] || [ -f /state/network-services/remote.json ]; then printf "locked pending\n"; else printf "locked\n"; fi; cat >/dev/null'`
	work, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(work, "docker", "run", "--rm", "-i", "--name", holder,
		"--label", "cxz.owner="+owner, "--label", "cxz.role=network-lock",
		"--network", "none", "--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges",
		"--mount", "type=volume,source="+volume+",target=/state", "--entrypoint", "/bin/sh", v.Config.Image, "-c", command)
	input, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		input.Close()
		return nil, nil, err
	}
	var logs bytes.Buffer
	cmd.Stderr = &logs
	if err = cmd.Start(); err != nil {
		cancel()
		input.Close()
		return nil, nil, err
	}
	done := make(chan error, 1)
	needsRecovery := false
	go func() {
		line, err := bufio.NewReader(output).ReadString('\n')
		needsRecovery = strings.TrimSpace(line) == "locked pending"
		if err == nil && strings.TrimSpace(line) != "locked" && !needsRecovery {
			err = fmt.Errorf("invalid lock holder acknowledgement")
		}
		done <- err
	}()
	abandoned := false
	limit := time.NewTimer(lockWait + startWait)
	defer limit.Stop()
	select {
	case err = <-done:
	case <-ctx.Done():
		abandoned = true
		cancel()
		err = ctx.Err()
		<-done
	case <-limit.C:
		abandoned = true
		cancel()
		err = fmt.Errorf("%w: Docker did not start the lock holder, or it did not answer, within %s", ErrBusy, lockWait+startWait)
		<-done
	}
	exited := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, output); _ = cmd.Wait(); cancel(); close(exited) }()
	cleanup := func() {
		input.Close()
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
			cancel()
			<-exited
		}
		cancel()
		removeHolder(holder, abandoned)
	}
	if err != nil {
		cleanup()
		if !abandoned && cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == lockBusyStatus {
			err = fmt.Errorf("%w: another update has held the lock for %s", ErrBusy, lockWait)
		}
		if text := strings.TrimSpace(logs.String()); text != "" {
			return nil, nil, fmt.Errorf("network service lock: %w: %.1000s", err, text)
		}
		return nil, nil, fmt.Errorf("network service lock: %w", err)
	}
	// Recovery executes in the manager, which already has Docker access. The
	// holder itself keeps no socket; the host has not changed any service yet.
	if needsRecovery {
		if _, err = dockerx.Run(work, "exec", name, "/usr/local/bin/cxz", "_recover-network-services", "/var/lib/cxz", name, owner); err != nil {
			cleanup()
			return nil, nil, fmt.Errorf("recover interrupted network service update (start manager if stopped): %w", err)
		}
	}
	return work, cleanup, nil
}
