package installer

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/githubauth"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/internal/versionpin"
)

// githubHosts is the host's gh configuration, with its tokens if they are in it.
func githubHosts() (map[string]map[string]any, error) {
	dir := os.Getenv("GH_CONFIG_DIR")
	if dir == "" {
		dir = os.Getenv("XDG_CONFIG_HOME")
		if dir == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, err
			}
			dir = filepath.Join(home, ".config")
		}
		dir = filepath.Join(dir, "gh")
	}
	hosts := map[string]map[string]any{}
	b, err := os.ReadFile(filepath.Join(dir, "hosts.yml"))
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("cannot read host gh configuration")
	}
	if len(b) > 1<<20 {
		return nil, fmt.Errorf("host gh configuration exceeds 1 MiB")
	}
	if len(b) > 0 {
		if yaml.Unmarshal(b, &hosts) != nil {
			return nil, fmt.Errorf("invalid host gh configuration")
		}
	}
	if hosts == nil {
		hosts = map[string]map[string]any{}
	}
	if os.Getenv("GH_TOKEN") != "" || os.Getenv("GITHUB_TOKEN") != "" {
		if hosts["github.com"] == nil {
			hosts["github.com"] = map[string]any{}
		}
	}
	if host := os.Getenv("GH_HOST"); host != "" {
		if hosts[host] == nil {
			hosts[host] = map[string]any{}
		}
	}
	for host := range hosts {
		if strings.ContainsAny(host, "/\\\r\n\x00 ") || strings.HasPrefix(host, "-") || host == "" {
			return nil, fmt.Errorf("invalid gh host name")
		}
	}
	return hosts, nil
}

// GitHubHost is a host that gh is logged in to, without the credential.
type GitHubHost struct {
	Host     string `json:"host"`
	User     string `json:"user,omitempty"`
	Protocol string `json:"protocol"`
}

// GitHubHosts is whose credentials [SyncGitHub] would copy. It does not read one
// from a keychain, so it does not know that they work.
func GitHubHosts() ([]GitHubHost, error) {
	hosts, err := githubHosts()
	if err != nil {
		return nil, err
	}
	out := []GitHubHost{}
	for _, host := range slices.Sorted(maps.Keys(hosts)) {
		user, _ := hosts[host]["user"].(string)
		out = append(out, GitHubHost{Host: host, User: user, Protocol: githubProtocol(hosts[host])})
	}
	return out, nil
}

func githubProtocol(config map[string]any) string {
	if config["git_protocol"] == "ssh" {
		return "ssh"
	}
	return "https"
}

// githubTokenPatience is how long gh may take to give a token, which it does at
// once unless it waits for a keychain.
var githubTokenPatience = 5 * time.Second

// Only the active credential for each configured host is exported. Neither
// command errors nor YAML errors may include secret-bearing output.
func githubSnapshot(ctx context.Context) ([]byte, int, error) {
	hosts, err := githubHosts()
	if err != nil {
		return nil, 0, err
	}
	result := map[string]map[string]string{}
	gh, _ := exec.LookPath("gh")
	for host, config := range hosts {
		token, _ := config["oauth_token"].(string)
		envToken := ""
		keys := []string{"GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN"}
		if host == "github.com" || strings.HasSuffix(host, ".ghe.com") {
			keys = []string{"GH_TOKEN", "GITHUB_TOKEN"}
		}
		for _, key := range keys {
			if value := os.Getenv(key); value != "" {
				envToken = value
				break
			}
		}
		if envToken != "" {
			token = envToken
		} else if gh != "" {
			call, cancel := context.WithTimeout(ctx, githubTokenPatience)
			cmd := exec.CommandContext(call, gh, "auth", "token", "--hostname", host)
			// What gh asked for the token may outlive it, holding its output open.
			cmd.WaitDelay = time.Second
			// Deliberately discard stderr; gh diagnostics can contain secrets.
			value, e := cmd.Output()
			cancel()
			if e == nil {
				token = strings.TrimSpace(string(value))
			} else {
				return nil, 0, fmt.Errorf("cannot export host gh credential: gh auth token failed, or did not answer in %s; unlock the keychain or log in with gh", githubTokenPatience)
			}
		}
		if token == "" {
			return nil, 0, fmt.Errorf("host gh credential is in a keychain; install gh on the host to export it")
		}
		if strings.ContainsAny(token, "\r\n\x00") || len(token) > 65536 {
			return nil, 0, fmt.Errorf("invalid host gh token")
		}
		user, _ := config["user"].(string)
		result[host] = map[string]string{"oauth_token": token, "git_protocol": githubProtocol(config), "user": user}
	}
	b, err := yaml.Marshal(result)
	return b, len(result), err
}

// SyncGitHub answers whether this host turned out to have no credential. It then
// still replaces the Manager's copy, so logging out here reaches projects too.
// Snapshot travels through stdin, not Docker argv/env or a host bind mount.
// The daemon's owned state volume is private; projects receive their own copy.
func SyncGitHub(ctx context.Context, root string, out io.Writer, projects ...*api.Project) (none bool, err error) {
	v, err := transport.Load(root)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	b, hosts, err := githubSnapshot(ctx)
	if err != nil {
		return false, err
	}
	c, err := dockerx.Inspect(ctx, v.Container)
	if err != nil {
		return false, err
	}
	if c.Config.Labels["cxz.owner"] != v.Owner || c.Config.Labels["cxz.role"] != "daemon" {
		return false, fmt.Errorf("refusing gh sync to unowned manager")
	}
	script := `set -eu
umask 077
mkdir -p /var/lib/cxz/host-gh
test ! -L /var/lib/cxz/host-gh
chmod 700 /var/lib/cxz/host-gh
tmp=$(mktemp /var/lib/cxz/host-gh/.hosts.XXXXXX)
trap 'rm -f "$tmp"' EXIT
cat > "$tmp"
mv -f "$tmp" /var/lib/cxz/host-gh/hosts.yml`
	if err = dockerx.Input(ctx, bytes.NewReader(b), "exec", "-i", v.Container, "sh", "-c", script); err != nil {
		return false, fmt.Errorf("could not sync host gh credentials to manager")
	}
	for _, p := range projects {
		if _, err = dockerx.Owned(ctx, p.ContainerId, v.Owner, p.Id); err != nil {
			return false, err
		}
		user := p.RemoteUser
		if user == "" {
			user = "root"
		}
		if err = githubauth.Inject(ctx, p.ContainerId, user, b); err != nil {
			return false, err
		}
	}
	if out != nil {
		if hosts == 0 {
			fmt.Fprintln(out, "cxz: no gh credentials on this host; projects get none")
		} else {
			fmt.Fprintf(out, "cxz: gh credentials for %d host(s) synced (project provisioning applies them)\n", hosts)
		}
	}
	return hosts == 0, nil
}

func readyWithGitHub(ctx context.Context, root string, v transport.Installation, out io.Writer) error {
	if err := waitReady(ctx, v, out); err != nil {
		return err
	}
	if versionpin.Pending(root) {
		return nil
	}
	// The Manager is installed and answers. Neither of these is worth failing
	// that for, or leaving out what is done after it.
	if err := SyncHostConfig(ctx, root, out); err != nil {
		return later(ctx, out, "Git settings were", err, "cxz gitconfig sync")
	}
	return nil
}
