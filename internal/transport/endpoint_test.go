package transport

import (
	"context"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

func TestEndpointValidation(t *testing.T) {
	for _, raw := range []string{"ssh://user@host:2222?state=%2Ftmp%2Fmy+state&binary=%2Fopt%2Fcxz", "ssh://my-host", "ssh://user@[::1]:22", "tcp://127.0.0.1:7349", "tcp://[::1]:7349", "hub://cxz.example/box", "hub://127.0.0.1:7443/@box", "hub://cxz.example/01a2aa89-cdf8-78ba-b6ff-193b232eaf96/"} {
		if _, err := ParseEndpoint(raw); err != nil {
			t.Fatal(raw, err)
		}
	}
	for _, raw := range []string{"", "https://host", "ssh://-oProxyCommand=x", "ssh://user:password@host", "ssh://host?exec=touch", "ssh://host?state=a&state=b", "ssh://host/path", "tcp://host", "tcp://host:0", "tcp://host:99999", "tcp://user@host:1234", "tcp://host:1234?token=x", "ssh://host#x", "ssh://host?binary=%00", "hub://cxz.example", "hub://cxz.example/", "hub:///box", "hub://token@cxz.example/box", "hub://cxz.example/box?token=x", "hub://cxz.example/box/more", "hub://cxz.example/..", "hub://cxz.example/%2e%2e%2fx", "hub://cxz.example/Box"} {
		if _, err := ParseEndpoint(raw); err == nil {
			t.Fatal("accepted", raw)
		}
	}
	e, err := ParseEndpoint("ssh://user@host:2222?state=%2Ftmp%2Fa%27b%3B%24%28echo+x%29")
	if err != nil {
		t.Fatal(err)
	}
	args := e.SSHArguments()
	if !strings.Contains(args[len(args)-1], `'"'"'`) || args[len(args)-2] != "host" {
		t.Fatal(args)
	}
	if _, err := DialEndpoint("tcp://127.0.0.1:7349", "", nil); err == nil {
		t.Fatal("missing token accepted")
	}
}

// The name a connection is written with is the one ssh resolves, not the one a
// TCP dial can use, so what `ssh -G` reports is what the relay is dialed by.
func TestDialHostComesFromTheResolvedSSHConfiguration(t *testing.T) {
	alias := "host build-host\nuser me\nhostname 10.0.0.5\nport 22\nproxyusefdpass no\n"
	if host, err := dialHost(alias, "build-host"); err != nil || host != "10.0.0.5" {
		t.Fatal(host, err)
	}
	// A host with no HostName of its own resolves to itself, which is then the
	// right answer rather than a special case.
	if host, err := dialHost("host plain\nhostname plain\n", "plain"); err != nil || host != "plain" {
		t.Fatal(host, err)
	}
	// Reached through a proxy there is no address to report, and reporting the
	// resolved name anyway would hand back one that cannot be dialed.
	for _, configuration := range []string{alias + "proxyjump bastion\n", alias + "proxycommand nc %h %p\n"} {
		if host, err := dialHost(configuration, "build-host"); err == nil {
			t.Fatal("a proxied host reported", host)
		}
	}
	if _, err := dialHost("proxyjump none\nproxycommand none\n", "build-host"); err == nil {
		t.Fatal("no hostname reported was accepted")
	}
}

// Asking the installed ssh is what keeps the parsing honest: `ssh -G` resolves
// the configuration and connects to nothing, so a host that is already an
// address comes back as itself.
func TestDialHostAsksTheInstalledSSH(t *testing.T) {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("no ssh client")
	}
	e, err := ParseEndpoint("ssh://someone@10.11.12.13:2222")
	if err != nil {
		t.Fatal(err)
	}
	host, err := e.SSHDialHost(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if host != "10.11.12.13" {
		t.Fatal("ssh resolved the host to", host)
	}
}

func TestReadRemoteToken(t *testing.T) {
	p := filepath.Join(t.TempDir(), "token")
	for _, value := range []string{"", "short", strings.Repeat("x", 4097), strings.Repeat("x", 32) + "\nsecond"} {
		os.WriteFile(p, []byte(value), 0600)
		if _, err := ReadToken(p); err == nil {
			t.Fatal("invalid token accepted")
		}
	}
	want := strings.Repeat("a", 64)
	os.WriteFile(p, []byte(want+"\n"), 0600)
	if got, err := ReadToken(p); err != nil || got != want {
		t.Fatal(got, err)
	}
}

func TestAuthenticatedTCPProxyUnaryAndWatch(t *testing.T) {
	backend := grpc.NewServer()
	h := health.NewServer()
	h.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(backend, h)
	buf := bufconn.Listen(1024 * 1024)
	go backend.Serve(buf)
	defer backend.Stop()
	upstream, err := grpc.NewClient("passthrough:///fixture", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return buf.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	token := strings.Repeat("secret", 8)
	proxy := authenticatedProxy(upstream, token)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go proxy.Serve(ln)
	defer proxy.Stop()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for _, credential := range []string{"wrong", token} {
		conn, err := DialEndpoint("tcp://"+ln.Addr().String(), credential, nil)
		if err != nil {
			t.Fatal(err)
		}
		client := healthpb.NewHealthClient(conn)
		response, err := client.Check(ctx, &healthpb.HealthCheckRequest{})
		if credential != token {
			if status.Code(err) != codes.Unauthenticated {
				t.Fatal("bad unary authentication", err)
			}
			watch, err := client.Watch(ctx, &healthpb.HealthCheckRequest{})
			if err == nil {
				_, err = watch.Recv()
			}
			if status.Code(err) != codes.Unauthenticated {
				t.Fatal("bad stream authentication", err)
			}
		} else {
			if err != nil || response.Status != healthpb.HealthCheckResponse_SERVING {
				t.Fatal(response, err)
			}
			watchCtx, stop := context.WithCancel(ctx)
			watch, err := client.Watch(watchCtx, &healthpb.HealthCheckRequest{})
			if err != nil {
				t.Fatal(err)
			}
			response, err = watch.Recv()
			if err != nil || response.Status != healthpb.HealthCheckResponse_SERVING {
				t.Fatal(response, err)
			}
			h.SetServingStatus("", healthpb.HealthCheckResponse_NOT_SERVING)
			response, err = watch.Recv()
			if err != nil || response.Status != healthpb.HealthCheckResponse_NOT_SERVING {
				t.Fatal(response, err)
			}
			stop()
			_, err = watch.Recv()
			if err == nil || err == io.EOF {
				t.Fatal("stream cancellation lost", err)
			}
			_, err = client.Check(ctx, &healthpb.HealthCheckRequest{Service: "missing"})
			if status.Code(err) != codes.NotFound {
				t.Fatal("upstream status lost", err)
			}
		}
		conn.Close()
	}
}

func TestLocalEndpointParsing(t *testing.T) {
	for _, raw := range []string{"local://", "local:///tmp/another-state", "unix:///tmp/cxz.sock"} {
		if _, err := ParseEndpoint(raw); err != nil {
			t.Fatal(raw, err)
		}
	}
	for _, raw := range []string{"unix://", "unix://host/socket", "unix:relative", "local://host", "unix:///tmp/a?token=secret", "local://#fragment"} {
		if _, err := ParseEndpoint(raw); err == nil {
			t.Fatal("accepted", raw)
		}
	}
}

// Remoteness and confidentiality are two questions. A client on the daemon host
// can write a secret itself; an ssh client cannot, but its link is encrypted;
// the exposed TCP surface is authenticated plaintext and must not carry one.
func TestConfidentialFollowsTheScheme(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name         string
		ctx          context.Context
		remote, safe bool
	}{
		{"unmarked", ctx, false, true},
		{"local", WithLocal(ctx), false, true},
		{"unix", WithScheme(WithLocal(ctx), "unix"), false, true},
		{"ssh", WithScheme(WithRemote(ctx), "ssh"), true, true},
		{"tcp", WithScheme(WithRemote(ctx), "tcp"), true, false},
		{"hub", WithScheme(WithRemote(ctx), "hub"), true, false},
		{"remote of unknown scheme", WithRemote(ctx), true, false},
	} {
		if got := IsRemote(c.ctx); got != c.remote {
			t.Fatal(c.name, "remote is", got)
		}
		if got := Confidential(c.ctx); got != c.safe {
			t.Fatal(c.name, "confidential is", got)
		}
	}
}
