package installer

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/lesomnus/cxz/internal/collectorbuild"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/cxzupdate"
	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/engine"
	"github.com/lesomnus/cxz/internal/networkservices"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/internal/versionpin"
	"github.com/lesomnus/cxz/internal/wisp"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

//go:embed image.Dockerfile
var dockerfile []byte

func Build(ctx context.Context, out io.Writer) (string, error) {
	platform, err := dockerx.Run(ctx, "info", "--format", "{{.OSType}}/{{.Architecture}}")
	if err != nil {
		return "", err
	}
	target := strings.NewReplacer("x86_64", "amd64", "aarch64", "arm64").Replace(strings.TrimSpace(string(platform)))
	if runtime.GOOS != "linux" || target != runtime.GOOS+"/"+runtime.GOARCH {
		return "", fmt.Errorf("local binary platform %s/%s differs from engine %s; install --image with a matching published image", runtime.GOOS, runtime.GOARCH, target)
	}
	exe, e := os.Executable()
	if e != nil {
		return "", e
	}
	f, e := os.Open(exe)
	if e != nil {
		return "", e
	}
	defer f.Close()
	recipe, uiDirectory, uiRevision, e := managerUIBuild()
	if e != nil {
		return "", e
	}
	h := sha256.New()
	h.Write(recipe)
	h.Write([]byte(uiRevision))
	if uiDirectory != "" {
		tw := tar.NewWriter(h)
		if e = writeUIArchive(tw, uiDirectory); e != nil {
			return "", e
		}
		if e = tw.Close(); e != nil {
			return "", e
		}
	}
	if _, e = io.Copy(h, f); e != nil {
		return "", e
	}
	tag := "cxz-manager:" + hex.EncodeToString(h.Sum(nil))[:16]
	if _, e = dockerx.Run(ctx, "image", "inspect", tag); e == nil {
		return tag, nil
	}
	f.Seek(0, 0)
	st, e := f.Stat()
	if e != nil {
		return "", e
	}
	rd, wr := io.Pipe()
	go func() {
		tw := tar.NewWriter(wr)
		e := tw.WriteHeader(&tar.Header{Name: "Dockerfile", Mode: 0644, Size: int64(len(recipe))})
		if e == nil {
			_, e = tw.Write(recipe)
		}
		if e == nil {
			e = tw.WriteHeader(&tar.Header{Name: "linux-" + runtime.GOARCH + "/cxz", Mode: 0755, Size: st.Size()})
		}
		if e == nil {
			_, e = io.Copy(tw, f)
		}
		if e == nil && uiDirectory != "" {
			e = writeUIArchive(tw, uiDirectory)
		}
		if e == nil {
			e = collectorbuild.Archive(tw, "collector-src/")
		}
		if e == nil {
			e = tw.Close()
		}
		wr.CloseWithError(e)
	}()
	defer rd.Close()
	c := exec.CommandContext(ctx, "docker", "build", "--label", "cxz.role=manager-image", "-t", tag, "--build-arg", "CXZ_WEB_REVISION="+uiRevision, "-")
	c.Stdin = rd
	c.Stdout = out
	c.Stderr = out
	if e = c.Run(); e != nil {
		return "", e
	}
	return tag, nil
}
func Install(ctx context.Context, root, workspaceRoot, image string, recreate bool, out io.Writer) error {
	if e := core.Prepare(root); e != nil {
		return e
	}
	lock, e := core.Lock(filepath.Join(root, "install.lock"))
	if e != nil {
		return e
	}
	defer lock.Close()
	p, e := versionpin.Load(root)
	if e != nil {
		return e
	}
	if p.Version != "" && !p.Ready {
		return versionpin.Check(root)
	}
	if p.Pinned() {
		if !p.Ready {
			return fmt.Errorf("version switch unfinished; retry cxz use %s", p.Version)
		}
		if p.Image == "" {
			return fmt.Errorf("frontend-only version pin; run cxz use --unpin before installing a manager, then pin again")
		}
		if image == "" {
			image = p.Image
		}
		if image != p.Image {
			return versionpin.Check(root)
		}
	}
	// A channel image records the last selection, not a version pin. Explicit
	// recreation (including self-update) must build from the current executable.
	if p.Ready && p.Channel != "" && image == "" && !recreate {
		image = p.Image
	}
	if err := InstallLocked(context.WithValue(ctx, installReservationKey{}, true), root, workspaceRoot, image, recreate, out); err != nil {
		return err
	}
	if recreate {
		return refreshNetworkServices(ctx, root, out)
	}
	return nil
}

// refreshNetworkServices moves the gateway and the relay to the manager that was
// just installed. That manager does the same by itself when automatic updates
// are on, so finding it at work, or not getting the lock from a slow Docker, is
// not a failed install: say what is left and how to finish it.
func refreshNetworkServices(ctx context.Context, root string, out io.Writer) error {
	err := RefreshWebLocked(ctx, root, out)
	if err == nil {
		err = RefreshRelayLocked(ctx, root, out)
	}
	if !errors.Is(err, networkservices.ErrBusy) {
		return err
	}
	v, loadErr := transport.Load(root)
	if loadErr != nil {
		return loadErr
	}
	look, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	report := networkservices.Inspect(look, v.Container, v.Owner)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	for _, s := range []struct {
		name, check, retry string
		state              networkservices.Service
	}{
		{"web gateway", "cxz web status", "cxz web up", report.Web},
		{"relay", "cxz expose status", "cxz expose up", report.Relay},
	} {
		if s.state.NeedsRefresh || s.state.Error != "" || report.Error != "" {
			fmt.Fprintf(out, "cxz: warning: the manager is installed, but its %s could not be moved to the new build here: %v. The manager does that by itself within a few minutes when automatic updates are on. Check it with %s; if it is still out of date, run %s.\n", s.name, err, s.check, s.retry)
		}
	}
	return nil
}

type installReservationKey struct{}

// InstallLocked is for the release-switch controller, which holds install.lock
// across stopping runtimes, replacing the manager and resuming sessions.
func InstallLocked(ctx context.Context, root, workspaceRoot, image string, recreate bool, out io.Writer) error {
	preferences, err := settings.Load(root)
	if err != nil {
		return err
	}
	telemetryConfig, err := json.Marshal(preferences.Telemetry)
	if err != nil {
		return err
	}
	v, e := transport.Load(root)
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	if os.IsNotExist(e) {
		owner := core.ID()
		v = transport.Installation{Owner: owner, Container: "cxz-" + owner[:12], StateVolume: "cxz-" + owner + "-state", ToolsVolume: "cxz-" + owner + "-tools"}
	}
	if workspaceRoot == "" {
		workspaceRoot = v.WorkspaceRoot
	}
	if workspaceRoot == "" {
		if host := os.Getenv("DOCKER_HOST"); host != "" && !strings.HasPrefix(host, "unix://") {
			workspaceRoot = "/workspaces"
		} else {
			workspaceRoot, _ = os.UserHomeDir()
		}
	}
	workspaceRoot, e = dockerx.EnginePath(workspaceRoot)
	if e != nil {
		return e
	}
	previousRoot := v.WorkspaceRoot
	v.WorkspaceRoot = workspaceRoot
	// Validate connectivity before replacing any existing manager.
	endpointArgs, e := dockerEndpoint()
	if e != nil {
		return e
	}
	if image == "" {
		image, e = Build(ctx, out)
		if e != nil {
			return e
		}
	}
	previousImage := v.Image
	secretRoot, e := wisp.HostSecretRoot(v.Owner)
	if e != nil {
		return e
	}
	v.Image = image
	// Pull/inspect the replacement before removing a healthy manager. A typo or
	// unavailable release must not cause avoidable downtime.
	if _, err := dockerx.Run(ctx, "image", "inspect", image); err != nil {
		if _, err = dockerx.Run(ctx, "pull", image); err != nil {
			return err
		}
	}
	if old, e := dockerx.Inspect(ctx, v.Container); e == nil {
		if old.Config.Labels["cxz.owner"] != v.Owner {
			return fmt.Errorf("daemon name is occupied by an unowned container")
		}

		if reserve, _ := ctx.Value(installReservationKey{}).(bool); reserve {
			reservation, e := cxzupdate.ReserveInstall(ctx, v.Container, v.Owner, image)
			if e != nil {
				return e
			}
			defer reservation()
		}

		if !recreate {
			if old.Config.Image != image || previousRoot != workspaceRoot {
				return fmt.Errorf("manager image or workspace root differs; use install --recreate (data retained)")
			}
			if !old.State.Running {
				if _, e = dockerx.Run(ctx, "start", old.ID); e != nil {
					return e
				}
			}
			return readyWithGitHub(ctx, root, v, out)
		}
		if previousImage != image && previousImage != "" {
			v.PreviousImage = previousImage
		}
		if e = core.WriteJSON(filepath.Join(root, "installation.json"), v); e != nil {
			return e
		}
		if _, e = dockerx.Run(ctx, "rm", "-f", old.ID); e != nil {
			return e
		}
	}
	// Persist identity before creating resources, including on a first attempt.
	if e = core.WriteJSON(filepath.Join(root, "installation.json"), v); e != nil {
		return e
	}
	for _, vol := range []string{v.StateVolume, v.ToolsVolume} {
		if e = dockerx.EnsureResource(ctx, "volume", vol, v.Owner, ""); e != nil {
			return e
		}
	}
	// Existing credentials stay on the daemon/project volumes. Only the helper
	// binary is refreshed, via atomic rename so running project processes survive.
	if _, e = dockerx.Run(ctx, "run", "--rm", "--label", "cxz.owner="+v.Owner, "--entrypoint", "sh", "--mount", "type=volume,source="+v.ToolsVolume+",target=/cxz/tools", image, "-c", "cp /usr/local/bin/cxz /cxz/tools/cxz.next && chmod 755 /cxz/tools/cxz.next && mv /cxz/tools/cxz.next /cxz/tools/cxz && cp /usr/local/bin/docker /cxz/tools/docker.next && chmod 755 /cxz/tools/docker.next && mv /cxz/tools/docker.next /cxz/tools/docker && mkdir -p /cxz/tools/docker-cli-plugins && for plugin in docker-compose docker-buildx; do cp /usr/local/libexec/docker/cli-plugins/$plugin /cxz/tools/docker-cli-plugins/$plugin.next && mv /cxz/tools/docker-cli-plugins/$plugin.next /cxz/tools/docker-cli-plugins/$plugin || exit 1; done"); e != nil {
		return e
	}
	args := []string{"run", "-d", "--name", v.Container, "--restart", "unless-stopped", "--label", "cxz.role=daemon", "--label", "cxz.owner=" + v.Owner, "--mount", "type=volume,source=" + v.StateVolume + ",target=/var/lib/cxz", "--mount", "type=volume,source=" + v.ToolsVolume + ",target=/cxz/tools", "--mount", "type=bind,source=" + workspaceRoot + ",target=" + workspaceRoot, "-e", "CXZ_OWNER=" + v.Owner, "-e", "CXZ_WORKSPACE_ROOT=" + workspaceRoot, "-e", "CXZ_TOOLS_VOLUME=" + v.ToolsVolume, "-e", "CXZ_STATE_VOLUME=" + v.StateVolume, "-e", "CXZ_MANAGER_IMAGE=" + image, "-e", "CXZ_MANAGER_CONTAINER=" + v.Container}
	args = append(args, "-e", "CXZ_TELEMETRY_CONFIG="+string(telemetryConfig))
	if p, e := versionpin.Load(root); e != nil {
		return e
	} else if p.Channel != "" {
		args = append(args, "-e", "CXZ_UPDATE_CHANNEL="+p.Channel)
	}
	args = append(args, "-e", "CXZ_HOST_UID="+strconv.Itoa(os.Getuid()), "-e", "CXZ_HOST_GID="+strconv.Itoa(os.Getgid()))
	// -v recreates this installation's empty directory after host reboot;
	// projects validate it is backed by the engine host's real tmpfs.
	args = append(args, "-v", secretRoot+":"+wisp.HostSecretsMount)
	if value := os.Getenv("CXZ_AUTO_UPDATE"); value != "" {
		args = append(args, "-e", "CXZ_AUTO_UPDATE="+value)
	}
	args = append(args, endpointArgs...)
	args = append(args, image, "--state", "/var/lib/cxz", "manager", "serve")
	if _, e = dockerx.Run(ctx, args...); e != nil {
		return e
	}
	return readyWithGitHub(ctx, root, v, out)
}

func dockerEndpoint() ([]string, error) {
	var args []string
	host := os.Getenv("DOCKER_HOST")
	if host == "" || strings.HasPrefix(host, "unix://") {
		path := strings.TrimPrefix(host, "unix://")
		if path == "" {
			path = "/var/run/docker.sock"
		}
		args = append(args, "--mount", "type=bind,source="+path+",target=/var/run/docker.sock", "-e", "DOCKER_HOST=unix:///var/run/docker.sock")
	} else {
		u, e := url.Parse(host)
		if e != nil || u.Scheme != "tcp" {
			return nil, fmt.Errorf("unsupported Docker endpoint")
		}
		if os.Getenv("DOCKER_TLS_VERIFY") != "" {
			return nil, fmt.Errorf("TLS Docker endpoints need an explicit configured manager image/mount setup")
		}
		ips, e := net.LookupHost(u.Hostname())
		if e != nil {
			return nil, e
		}
		u.Host = net.JoinHostPort(ips[0], u.Port())
		args = append(args, "-e", "DOCKER_HOST="+u.String())
	}
	return args, nil
}

func waitReady(ctx context.Context, v transport.Installation, out io.Writer) error {
	for i := 0; i < 150; i++ {
		if e := dockerx.Input(ctx, bytes.NewReader(nil), "exec", v.Container, "/usr/local/bin/cxz", "--state", "/var/lib/cxz", "_ready"); e == nil {
			fmt.Fprintln(out, "cxz installed:", v.Container, "workspace root:", v.WorkspaceRoot)
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return fmt.Errorf("daemon did not become ready; inspect docker logs %s", v.Container)
}
func Uninstall(ctx context.Context, root string) error {
	v, e := transport.Load(root)
	if e != nil {
		return e
	}
	c, e := dockerx.Inspect(ctx, v.Container)
	if e != nil {
		return e
	}
	if c.Config.Labels["cxz.owner"] != v.Owner {
		return fmt.Errorf("refusing unowned daemon")
	}
	if e = removeWeb(ctx, v); e != nil {
		return e
	}
	if e = (engine.Engine{Owner: v.Owner}).Down(ctx); e != nil {
		return e
	}
	if _, e = dockerx.Run(ctx, "rm", "-f", c.ID); e != nil {
		return e
	}
	return nil /* locator and named volumes deliberately retained for install */
}
