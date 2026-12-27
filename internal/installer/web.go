package installer

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/lesomnus/cxz/internal/configeditor"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/hostaudit"
	"github.com/lesomnus/cxz/internal/hubstore"
	"github.com/lesomnus/cxz/internal/networkservices"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/internal/webconfig"
	"github.com/lesomnus/cxz/internal/webui"
)

// InstallWeb shares only the Manager's run directory, never its database or Docker socket.
func InstallWeb(ctx context.Context, root string, cfg webconfig.Config, out io.Writer) error {
	lock, err := core.Lock(filepath.Join(root, "install.lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	v, err := transport.Load(root)
	if err != nil {
		return fmt.Errorf("install the Manager first: %w", err)
	}
	ctx, release, err := networkservices.LockHost(ctx, v.Container, v.Owner)
	if err != nil {
		return err
	}
	defer release()
	manager, err := dockerx.Owned(ctx, v.Container, v.Owner, "")
	if err != nil {
		return err
	}
	v.Image = manager.Config.Image
	if !manager.State.Running {
		return fmt.Errorf("start the Manager with cxz install first")
	}
	if cfg.ConnectionID == "" {
		saved, err := webconfig.Load(filepath.Join(root, "web-installation.json"), true)
		if err != nil {
			return err
		}
		cfg.ConnectionID = saved.ConnectionID
		if cfg.ConnectionID == "" {
			cfg.ConnectionID = uuid.NewSHA1(uuid.NameSpaceURL, []byte(cfg.Origin)).String()
		}
	}
	if err = replaceWeb(ctx, root, v, cfg, out); err != nil {
		return err
	}
	return core.WriteJSON(filepath.Join(root, "web-installation.json"), cfg)
}

// RefreshWebLocked is called under install.lock after a Manager/version update.
// A deliberately stopped or removed web container stays stopped/removed.
func RefreshWebLocked(ctx context.Context, root string, out io.Writer) error {
	b, err := os.ReadFile(filepath.Join(root, "web-installation.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var cfg webconfig.Config
	if err = json.Unmarshal(b, &cfg); err != nil {
		return err
	}
	v, err := transport.Load(root)
	if err != nil {
		return err
	}
	ctx, release, err := networkservices.LockHost(ctx, v.Container, v.Owner)
	if err != nil {
		return err
	}
	defer release()
	v, err = liveInstallation(ctx, root)
	if err != nil {
		return err
	}

	old, exists, err := findWeb(ctx, v)
	if err != nil || !exists {
		return err
	}
	if !old.State.Running {
		return nil
	}
	// No-op after a successful retry; changing configuration is explicit web up.
	// A Manager that updates itself may have been here first. It gives the new
	// container what the old one had, which was no audit before there was one.
	if old.Config.Image == v.Image && recordsChanges(old) {
		return nil
	}
	if err = replaceWeb(ctx, root, v, cfg, out); err != nil {
		return fmt.Errorf("Manager updated but web update failed; retry cxz web up: %w", err)
	}
	return nil
}

const auditTarget = "/web/audit"

// recordsChanges is whether a gateway has the audit directory of its host.
func recordsChanges(c dockerx.Container) bool {
	for _, m := range c.Mounts {
		if m.Destination == auditTarget {
			return true
		}
	}
	return false
}

func findWeb(ctx context.Context, v transport.Installation) (dockerx.Container, bool, error) {
	cs, err := dockerx.List(ctx, "name=^/"+v.Container+"-web$")
	if err != nil {
		return dockerx.Container{}, false, err
	}
	if len(cs) == 0 {
		return dockerx.Container{}, false, nil
	}
	if len(cs) != 1 || cs[0].Config.Labels["cxz.owner"] != v.Owner || cs[0].Config.Labels["cxz.role"] != "web" {
		return dockerx.Container{}, false, fmt.Errorf("web container name is occupied by an unowned container")
	}
	return cs[0], true, nil
}

func webArgs(v transport.Installation, cfg webconfig.Config, configEditorDir, auditDir, connectionsFile, identityFile string) ([]string, error) {
	host, port, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		return nil, fmt.Errorf("web listen: %w", err)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return nil, fmt.Errorf("web listen must have a fixed port from 1 to 65535")
	}
	if host != "" && net.ParseIP(host) == nil {
		return nil, fmt.Errorf("installed web listen host must be an IP address")
	}
	// The gateway binds every interface of its own network namespace, so this
	// publish address is the only thing deciding whether it can be reached from
	// a network -- and therefore the only place a plaintext origin can be gated.
	if cfg.Certificate == "" && !webui.Loopback(host) {
		return nil, fmt.Errorf("a plaintext gateway must publish on a loopback address, not %q; configure an https origin with tls_cert and tls_key to serve a network", cfg.Listen)
	}
	publish := port + ":7350"
	if host != "" {
		publish = net.JoinHostPort(host, port) + ":7350"
	}
	// Host-owned 0600 keys need DAC_OVERRIDE for container root. The root
	// filesystem and all mounts remain read-only, but for the audit of changes to
	// the host and the state directory of a hub with identities; no other
	// capabilities are granted.
	args := []string{"run", "-d", "--name", v.Container + "-web", "--restart", "unless-stopped", "--label", "cxz.role=web", "--label", "cxz.owner=" + v.Owner, "--read-only", "--cap-drop=ALL", "--cap-add=DAC_OVERRIDE", "--security-opt=no-new-privileges", "--publish", publish, "--mount", "type=volume,source=" + v.StateVolume + ",target=/var/lib/cxz/run,volume-subpath=run,readonly"}
	mounts := [][2]string{{cfg.TokenFile, "token"}}
	if cfg.Certificate != "" {
		mounts = append(mounts, [2]string{cfg.Certificate, "certificate.pem"}, [2]string{cfg.Key, "key.pem"})
	}
	// The one place the container can write: memory, holding how it stands with
	// the hub, for WebStatus to read. As a variable, an older image ignores it.
	if cfg.Hub != nil {
		args = append(args, "--tmpfs", webui.AttachStateDir+":rw,noexec,nosuid,nodev,size=64k,mode=0700", "-e", webui.AttachStateEnv+"="+webui.AttachStatePath)
	}
	for _, pair := range mounts {
		args = append(args, "--mount", "type=bind,source="+pair[0]+",target=/web/"+pair[1]+",readonly")
	}
	if configEditorDir != "" {
		args = append(args, "--mount", "type=bind,source="+configEditorDir+",target=/web/configuration-editor,readonly",
			"-e", configeditor.SocketEnv+"=/web/configuration-editor/host.sock")
	}
	// Its log goes with the container; this stays. The files in it are the host
	// user's already.
	if auditDir != "" {
		args = append(args, "--mount", "type=bind,source="+auditDir+",target="+auditTarget, "-e", hostaudit.Env+"="+auditTarget)
	}
	// Each fronted connection's token is mounted where the generated
	// connections file says it is, so a path that means something on the host
	// is not handed to a container that cannot see it.
	for _, c := range cfg.Connections {
		args = append(args, "--mount", "type=bind,source="+c.TokenFile+",target="+webconfig.ConnectionTokenDir+"/"+c.Name+",readonly")
	}
	if connectionsFile != "" {
		args = append(args, "--mount", "type=bind,source="+connectionsFile+",target="+webconfig.ConnectionsPath+",readonly")
	}
	if h := cfg.Hub; h != nil {
		args = append(args, "--mount", "type=bind,source="+h.TokenFile+",target="+webconfig.HubTokenPath+",readonly")
		if h.CAFile != "" {
			args = append(args, "--mount", "type=bind,source="+h.CAFile+",target="+webconfig.HubCAPath+",readonly")
		}
	}
	if i := cfg.Identity; i != nil {
		args = append(args, "--mount", "type=bind,source="+i.StateDir+",target="+webconfig.IdentityStateDir)
		if i.OIDC != nil {
			args = append(args, "--mount", "type=bind,source="+i.OIDC.ClientSecretFile+",target="+webconfig.OIDCClientSecretPath+",readonly")
			if i.OIDC.CAFile != "" {
				args = append(args, "--mount", "type=bind,source="+i.OIDC.CAFile+",target="+webconfig.OIDCCAPath+",readonly")
			}
		}
		if r := i.Roster; r != nil {
			args = append(args, "--mount", "type=bind,source="+r.KeyFile+",target="+webconfig.RosterKeyPath+",readonly")
			if r.CAFile != "" {
				args = append(args, "--mount", "type=bind,source="+r.CAFile+",target="+webconfig.RosterCAPath+",readonly")
			}
		}
		args = append(args, "--mount", "type=bind,source="+identityFile+",target="+webconfig.IdentityPath+",readonly")
	}
	args = append(args, v.Image, "--state", "/var/lib/cxz", "-x", "_web-serve", "--listen", "0.0.0.0:7350", "--origin", cfg.Origin, "--access-token-file", "/web/token")
	if connectionsFile != "" {
		args = append(args, "--connections-file", webconfig.ConnectionsPath)
	}
	if cfg.Identity != nil {
		args = append(args, "--identity-file", webconfig.IdentityPath)
	}
	if cfg.ConnectionAlias != "" {
		args = append(args, "--connection-alias", cfg.ConnectionAlias)
	}
	if cfg.ConnectionID != "" {
		args = append(args, "--connection-id", cfg.ConnectionID)
	}
	if cfg.Certificate != "" {
		args = append(args, "--tls-cert", "/web/certificate.pem", "--tls-key", "/web/key.pem")
	}
	// Behind a proxy on this host that ends TLS; still published on loopback
	// only, which the check above requires of any plaintext gateway.
	if cfg.TLSProxy {
		args = append(args, "--tls-proxy")
	}
	if cfg.HostChanges {
		args = append(args, "--host-changes")
	}
	if h := cfg.Hub; h != nil {
		args = append(args, "--hub", h.Origin, "--hub-token-file", webconfig.HubTokenPath)
		if h.CAFile != "" {
			args = append(args, "--hub-ca-file", webconfig.HubCAPath)
		}
	}
	return args, nil
}

// CheckWeb is what [InstallWeb] refuses of a configuration before it touches the
// running gateway, and also a certificate that is not for the origin's host.
func CheckWeb(cfg webconfig.Config) error {
	if _, err := cfg.Runtime(); err != nil {
		return err
	}
	if _, err := webArgs(transport.Installation{}, cfg, "", "", "", ""); err != nil {
		return err
	}
	if cfg.Certificate == "" {
		return nil
	}
	leaf, err := readLeaf(cfg.Certificate)
	if err != nil {
		return err
	}
	origin, err := url.Parse(cfg.Origin)
	if err != nil {
		return err
	}
	if err = leaf.VerifyHostname(origin.Hostname()); err != nil {
		return fmt.Errorf("the certificate is not for %s: %w", origin.Hostname(), err)
	}
	return nil
}

func replaceWeb(ctx context.Context, root string, v transport.Installation, cfg webconfig.Config, out io.Writer) error {
	if _, err := cfg.Runtime(); err != nil {
		return err
	}
	dir, err := configeditor.PrepareSocketDir(root)
	if err != nil {
		return err
	}
	audit, err := hostaudit.Prepare(root)
	if err != nil {
		return err
	}
	connections, err := webconfig.WriteConnections(root, cfg.Connections)
	if err != nil {
		return err
	}
	if cfg.Identity != nil {
		if webconfig.Contains(cfg.Identity.StateDir, root) {
			return fmt.Errorf("identity state_dir %s also holds this installation's state; give the hub a directory of its own", cfg.Identity.StateDir)
		}
		// Made here so that it exists to be mounted, and is the host user's.
		if err = hubstore.Prepare(cfg.Identity.StateDir); err != nil {
			return err
		}
	}
	identity, err := webconfig.WriteIdentity(root, cfg.Identity)
	if err != nil {
		return err
	}
	args, err := webArgs(v, cfg, dir, audit, connections, identity)
	if err != nil {
		return err
	}
	old, exists, err := findWeb(ctx, v)
	if err != nil {
		return err
	}
	// Validate the target image and command before disrupting a working gateway.
	if _, err = dockerx.Run(ctx, "run", "--rm", "--entrypoint", "/usr/local/bin/cxz", v.Image, "_web-serve", "--help"); err != nil {
		return fmt.Errorf("target image does not support web: %w", err)
	}
	name := v.Container + "-web"
	backup := name + "-previous-" + core.ID()[:12]
	if exists {
		if _, err = dockerx.Run(ctx, "rename", old.ID, backup); err != nil {
			return err
		}
		if _, err = dockerx.Run(ctx, "stop", "--time", "10", old.ID); err != nil {
			_, _ = dockerx.Run(context.WithoutCancel(ctx), "rename", old.ID, name)
			return err
		}
	}
	created := false
	rollback := func(cause error) error {
		recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if created {
			if _, e := dockerx.Run(recovery, "rm", "-f", name); e != nil {
				return fmt.Errorf("%w; rollback removal failed: %v (previous container %s)", cause, e, backup)
			}
		}
		if exists {
			if _, e := dockerx.Run(recovery, "rename", old.ID, name); e != nil {
				return fmt.Errorf("%w; rollback rename failed: %v", cause, e)
			}
			if old.State.Running {
				if _, e := dockerx.Run(recovery, "start", old.ID); e != nil {
					return fmt.Errorf("%w; rollback start failed: %v", cause, e)
				}
			}
		}
		return cause
	}
	if _, err = dockerx.Run(ctx, args...); err != nil {
		// docker run can create a container before failing to start it.
		c, found, e := findWeb(ctx, v)
		if e == nil && found {
			created = c.ID != old.ID
		}
		return rollback(err)
	}
	created = true
	origin, _ := url.Parse(cfg.Origin)
	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for {
		// Probe through the container itself, on the scheme it serves. This is a
		// startup check; browsers still verify a configured certificate normally.
		_, err = dockerx.Run(probeCtx, "exec", name, "curl", "--silent", "--show-error", "--fail", "--insecure", "--max-time", "2", "--header", "Host: "+origin.Host, origin.Scheme+"://127.0.0.1:7350/")
		if err == nil {
			break
		}
		select {
		case <-probeCtx.Done():
			logs, _ := dockerx.Run(ctx, "logs", "--tail", "15", name)
			return rollback(fmt.Errorf("web did not become ready: %w; logs: %.2000s", err, logs))
		case <-time.After(200 * time.Millisecond):
		}
	}
	if exists {
		if _, err = dockerx.Run(ctx, "rm", old.ID); err != nil {
			return fmt.Errorf("web updated; remove retained container %s: %w", backup, err)
		}
	}
	fmt.Fprintf(out, "cxz web up: %s · %s\n", name, cfg.Origin)
	return nil
}

// WebState is everything the host can say about the gateway without asking a
// browser: what it would serve, what is actually running, and whether the two
// still agree with the Manager it forwards to.
type WebState struct {
	ConfigPath        string `json:"config_path,omitempty"`
	Origin            string `json:"origin,omitempty"`
	Listen            string `json:"published,omitempty"`
	TLS               bool   `json:"tls"`
	TokenFile         string `json:"token_file,omitempty"`
	TokenPresent      bool   `json:"token_present"`
	CertificateExpiry string `json:"certificate_expires,omitempty"`
	// CertificateNames are the hosts it is for.
	CertificateNames []string `json:"certificate_names,omitempty"`
	Container        string   `json:"container,omitempty"`
	State            string   `json:"state"`
	Image            string   `json:"image,omitempty"`
	ManagerImage     string   `json:"manager_image,omitempty"`
	NeedsRefresh     bool     `json:"needs_refresh"`
	// Unrecorded is a gateway from before there was an audit: what it changes of
	// the host is in its log only.
	Unrecorded bool `json:"audit_missing,omitempty"`
	// Hub is what the running gateway says of the hub it attaches to.
	Hub webui.AttachState `json:"hub"`
	// Applied is where the gateway serves by what `cxz web up` applied last, and
	// Pending the settings that were saved since and differ from that.
	Applied *WebAddress `json:"applied,omitempty"`
	Pending []string    `json:"pending,omitempty"`
}

type WebAddress struct {
	Listen string `json:"listen"`
	Origin string `json:"origin"`
}

// WebApplied compares a configuration with what `cxz web up` applied last.
func WebApplied(root string, cfg webconfig.Config) (*WebAddress, []string) {
	applied, err := webconfig.Load(filepath.Join(root, "web-installation.json"), false)
	if err != nil {
		return nil, nil
	}
	// One that was not chosen was given it by applying it.
	if cfg.ConnectionID == "" {
		cfg.ConnectionID = applied.ConnectionID
	}
	is, was := webSettings(cfg), webSettings(applied)
	var pending []string
	for name := range is {
		if !bytes.Equal(is[name], was[name]) {
			pending = append(pending, name)
		}
	}
	for name := range was {
		if is[name] == nil {
			pending = append(pending, name)
		}
	}
	slices.Sort(pending)
	return &WebAddress{applied.Listen, applied.Origin}, pending
}

func webSettings(cfg webconfig.Config) map[string]json.RawMessage {
	var out map[string]json.RawMessage
	data, _ := json.Marshal(cfg)
	_ = json.Unmarshal(data, &out)
	return out
}

// WebStatus reports rather than fails: a host with no Manager, no configuration
// or no container is a state to read, not an error to recover from. Only a
// question that cannot be answered -- a broken Docker, an unowned container of
// the same name -- is returned as one.
func WebStatus(ctx context.Context, root string, cfg webconfig.Config, configPath string) (WebState, error) {
	s := WebState{ConfigPath: configPath, Origin: cfg.Origin, Listen: cfg.Listen, TLS: cfg.Certificate != "", TokenFile: cfg.TokenFile, State: "not installed", Hub: webui.AttachState{State: "not configured"}}
	if configPath != "" {
		s.Applied, s.Pending = WebApplied(root, cfg)
	}
	if cfg.Hub != nil {
		s.Hub = webui.AttachState{Hub: cfg.Hub.Origin, State: "gateway is not running"}
	}
	if cfg.TokenFile != "" {
		_, err := os.Stat(cfg.TokenFile)
		s.TokenPresent = err == nil
	}
	if cfg.Certificate != "" {
		if leaf, err := readLeaf(cfg.Certificate); err == nil {
			s.CertificateExpiry = leaf.NotAfter.UTC().Format(time.RFC3339)
			s.CertificateNames = leaf.DNSNames
			for _, ip := range leaf.IPAddresses {
				s.CertificateNames = append(s.CertificateNames, ip.String())
			}
		}
	}
	v, err := transport.Load(root)
	if err != nil {
		s.State = "Manager is not installed"
		return s, nil
	}
	manager, err := dockerx.Owned(ctx, v.Container, v.Owner, "")
	if err != nil {
		return s, err
	}
	if manager.Config.Labels["cxz.role"] != "daemon" {
		return s, fmt.Errorf("invalid manager role")
	}
	v.Image = manager.Config.Image
	s.Container, s.ManagerImage = v.Container+"-web", v.Image
	c, exists, err := findWeb(ctx, v)
	if err != nil {
		return s, err
	}
	if !exists {
		return s, nil
	}
	s.State, s.Image = c.State.Status, c.Config.Image
	// A gateway left behind by a version switch serves last version's UI against
	// this version's Manager, which is the one skew a reader cannot see.
	s.NeedsRefresh = c.State.Running && c.Config.Image != v.Image
	s.Unrecorded = c.State.Running && !recordsChanges(c)
	if cfg.Hub != nil && c.State.Running {
		s.Hub = attachState(ctx, c.ID, cfg.Hub.Origin)
	}
	return s, nil
}

// attachState asks the gateway, not the configuration: that one names a hub says
// nothing about whether the hub took the gateway, or whether the gateway running
// was started with it.
func attachState(ctx context.Context, container, origin string) webui.AttachState {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var s webui.AttachState
	b, err := dockerx.Run(ctx, "exec", container, "cat", webui.AttachStatePath)
	if err != nil || json.Unmarshal(b, &s) != nil || s.State == "" {
		return webui.AttachState{Hub: origin, State: "unknown", LastError: "the running gateway does not report it; run cxz web up"}
	}
	return s
}

func readLeaf(path string) (*x509.Certificate, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	for block, rest := pem.Decode(b); block != nil; block, rest = pem.Decode(rest) {
		if block.Type == "CERTIFICATE" {
			return x509.ParseCertificate(block.Bytes)
		}
	}
	return nil, fmt.Errorf("no certificate in %s", path)
}

func UninstallWeb(ctx context.Context, root string) error {
	lock, err := core.Lock(filepath.Join(root, "install.lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	v, err := transport.Load(root)
	if err != nil {
		return err
	}
	ctx, release, err := networkservices.LockHost(ctx, v.Container, v.Owner)
	if err != nil {
		return err
	}
	defer release()
	v, err = liveInstallation(ctx, root)
	if err != nil {
		return err
	}

	return removeWeb(ctx, v)
}

func removeWeb(ctx context.Context, v transport.Installation) error {
	c, exists, err := findWeb(ctx, v)
	if err != nil {
		return err
	}
	if exists {
		if _, err = dockerx.Run(ctx, "rm", "-f", c.ID); err != nil {
			return err
		}
	}
	return nil
}
