//go:build !windows

package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/xli/xlitest"
)

// proxiedHub is a hub at a name that resolves nowhere, so that only the proxy
// leads to it, each with a CA of its own.
const proxiedHub = "hub.invalid"

func writeCertificate(t *testing.T, path, name string, ips ...net.IP) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		DNSNames: []string{name}, IPAddresses: ips, IsCA: true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// The environment is read once in a process, so each case is one of its own.
func TestWebJoinInAnEnvironment(t *testing.T) {
	encoded := os.Getenv("CXZ_TEST_WEB_JOIN")
	if encoded == "" {
		t.Skip("run by TestWebJoinHonoursTheEnvironmentsProxy")
	}
	var args []string
	if err := json.Unmarshal([]byte(encoded), &args); err != nil {
		t.Fatal(err)
	}
	result := xlitest.Run(t, newRoot(t.TempDir()), args...)
	fmt.Printf("stdout=%s\nerr=%v\n", result.Stdout, result.Err)
}

func TestWebJoinHonoursTheEnvironmentsProxy(t *testing.T) {
	dir := t.TempDir()
	hubCA, proxyCA := filepath.Join(dir, "hub.pem"), filepath.Join(dir, "proxy.pem")
	const credential = "credential-0123456789abcdef01234567"
	hub := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != proxiedHub || r.URL.Path != attach.JoinPath || attach.Bearer(r) != "once" {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		fmt.Fprintf(w, `{"id":"1","name":"box","token":%q}`, credential)
	}))
	hub.TLS = &tls.Config{Certificates: []tls.Certificate{writeCertificate(t, hubCA, proxiedHub)}}
	hub.StartTLS()
	defer hub.Close()

	var mu sync.Mutex
	var connects []string
	tunnel := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, _ := (&http.Request{Header: http.Header{"Authorization": r.Header["Proxy-Authorization"]}}).BasicAuth()
		mu.Lock()
		connects = append(connects, r.Method+" "+r.RequestURI+" "+user+":"+password)
		mu.Unlock()
		up, err := net.Dial("tcp", hub.Listener.Addr().String())
		if err != nil {
			http.Error(w, "unreachable", http.StatusBadGateway)
			return
		}
		defer up.Close()
		conn, brw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\n\r\n")
		go func() {
			_, _ = io.Copy(up, brw)
			up.Close()
		}()
		_, _ = io.Copy(conn, up)
	})
	plain := httptest.NewServer(tunnel)
	defer plain.Close()
	secure := httptest.NewUnstartedServer(tunnel)
	secure.TLS = &tls.Config{Certificates: []tls.Certificate{writeCertificate(t, proxyCA, "proxy.invalid", net.IPv4(127, 0, 0, 1))}}
	secure.StartTLS()
	defer secure.Close()

	joined := "stdout=" + credential
	for _, tc := range []struct {
		name     string
		env      []string
		says     string
		connects []string
	}{
		{"through it", []string{"HTTPS_PROXY=" + plain.URL}, joined, []string{"CONNECT hub.invalid:443 :"}},
		{"with credentials", []string{"https_proxy=" + strings.Replace(plain.URL, "://", "://alice:s3cr3t@", 1)}, joined, []string{"CONNECT hub.invalid:443 alice:s3cr3t"}},
		{"an https proxy, by the system's roots", []string{"HTTPS_PROXY=" + secure.URL, "SSL_CERT_FILE=" + proxyCA}, joined, []string{"CONNECT hub.invalid:443 :"}},
		{"an https proxy the system does not know", []string{"HTTPS_PROXY=" + secure.URL}, "proxy " + secure.URL + ": tls: failed to verify", nil},
		// The name resolves nowhere: dialing it directly is failing at that.
		{"but not where NO_PROXY has the hub", []string{"HTTPS_PROXY=" + plain.URL, "NO_PROXY=" + proxiedHub}, "lookup " + proxiedHub, nil},
		{"but not HTTP_PROXY", []string{"HTTP_PROXY=" + plain.URL}, "lookup " + proxiedHub, nil},
		{"SOCKS", []string{"HTTPS_PROXY=socks5://alice:s3cr3t@127.0.0.1:1080"}, `proxy socks5://127.0.0.1:1080: unsupported scheme "socks5", want http or https`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args, _ := json.Marshal([]string{"web", "join", "--print", "--token", "once", "--hub-ca-file", hubCA, "https://" + proxiedHub})
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestWebJoinInAnEnvironment$", "-test.v")
			cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool {
				name, _, _ := strings.Cut(strings.ToUpper(v), "=")
				return strings.HasSuffix(name, "_PROXY") || strings.HasPrefix(name, "SSL_CERT_")
			})
			cmd.Env = append(append(cmd.Env, "CXZ_TEST_WEB_JOIN="+string(args)), tc.env...)
			mu.Lock()
			connects = nil
			mu.Unlock()
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(out), tc.says) {
				t.Fatalf("%v\n%s", err, out)
			}
			if tc.says != joined && strings.Contains(string(out), "s3cr3t") {
				t.Fatalf("leaks the proxy's password: %s", out)
			}
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(connects, tc.connects) {
				t.Fatalf("proxy saw %q, want %q", connects, tc.connects)
			}
		})
	}
}
