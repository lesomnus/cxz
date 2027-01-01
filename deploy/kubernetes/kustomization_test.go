package kubernetes_test

import (
	"bytes"
	"cmp"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

// Only the fields needed to check the rendered wiring.
type ref struct{ Name, Key string }
type variable struct {
	Name, Value string
	From        struct {
		Secret ref `yaml:"secretKeyRef"`
	} `yaml:"valueFrom"`
}
type container struct {
	Name string
	Args []string
	Env  []variable
	From []struct {
		Config ref `yaml:"configMapRef"`
	} `yaml:"envFrom"`
}

func (c container) env(name string) variable {
	for _, e := range c.Env {
		if e.Name == name {
			return e
		}
	}
	return variable{}
}

type resource struct {
	Kind     string
	Metadata ref
	Data     map[string]string
	Rules    []struct{ Resources, Verbs []string }
	Spec     struct {
		Type     string
		Template struct {
			Spec struct{ Containers []container }
		}
	}
}

// Render with the same command as an installer, without contacting a cluster.
func render(t *testing.T, path string) map[string]resource {
	t.Helper()
	cmd := exec.Command("kubectl", "kustomize", path)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	objects := map[string]resource{}
	decoder := yaml.NewDecoder(bytes.NewReader(out))
	for {
		var obj resource
		if err := decoder.Decode(&obj); err == io.EOF {
			return objects
		} else if err != nil {
			t.Fatal(err)
		}
		objects[obj.Kind+"/"+obj.Metadata.Name] = obj
	}
}

func TestInstallations(t *testing.T) {
	if _, err := exec.LookPath("kubectl"); err != nil {
		t.Skip("kubectl is needed to render the Kubernetes overlays")
	}
	for _, tc := range []struct {
		path                      string
		attach, externalDB, relay bool
		ca, origin                string
	}{
		{path: "standalone"},
		{path: "worker", attach: true},
		{path: "examples/private-ca", attach: true, ca: "/hub/ca.crt"},
		{path: "examples/external-clickhouse", attach: true, externalDB: true},
		{path: "examples/alice", externalDB: true, relay: true, origin: "https://alice.cxz.example"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			objects := render(t, tc.path)
			containers := map[string]container{}
			for _, c := range objects["Deployment/cxz-manager"].Spec.Template.Spec.Containers {
				containers[c.Name] = c
			}
			if !tc.relay {
				for key, obj := range objects {
					if obj.Kind == "Ingress" || obj.Kind == "Secret" || (obj.Kind == "Service" && obj.Spec.Type != "" && obj.Spec.Type != "ClusterIP") {
						t.Errorf("unexpected resource %s", key)
					}
				}
			}
			nodePort := objects["Service/cxz-manager"].Spec.Type == "NodePort"
			if nodePort != tc.relay || (containers["relay"].Name != "") != tc.relay {
				t.Error("relay container and NodePort must be opt-in")
			}
			web, manager := containers["web"], containers["manager"]
			if web.Name == "" || containers["collector"].Name == "" || len(manager.From) != 1 {
				t.Fatal("missing gateway, collector or manager configuration")
			}
			if slices.Contains(web.Args, "--hub") != tc.attach || web.env("CXZ_HUB_CA_FILE").Value != tc.ca {
				t.Errorf("unexpected attachment configuration: %+v", web)
			}
			if tc.attach && (web.env("CXZ_HUB_ORIGIN").From.Secret != (ref{"cxz-hub", "origin"}) || !slices.Contains(web.Args, "/hub/token")) {
				t.Error("expected hub origin and attachment credential from cxz-hub")
			}
			origin := cmp.Or(tc.origin, "http://127.0.0.1:7350")
			if got := web.env("CXZ_WEB_ORIGIN").Value; got != origin || !slices.Contains(web.Args, "$(CXZ_WEB_ORIGIN)") {
				t.Errorf("web origin %q, want %q: %q", got, origin, web.Args)
			}
			for _, kind := range []string{"Deployment", "Service", "PersistentVolumeClaim", "ConfigMap"} {
				if _, ok := objects[kind+"/cxz-telemetry-db"]; ok == tc.externalDB {
					t.Errorf("unexpected database %s presence: %t", kind, ok)
				}
			}
			name := manager.From[0].Config.Name
			data := objects["ConfigMap/"+name].Data
			if !strings.HasPrefix(name, "cxz-telemetry-") || data == nil {
				t.Fatalf("missing hashed database configuration %q", name)
			}
			if tc.externalDB {
				if data["CXZ_TELEMETRY_DB_HOST"] != "" || data["CXZ_TELEMETRY_DB_HTTP"] == "" || data["CXZ_TELEMETRY_DB_NATIVE"] == "" {
					t.Errorf("incomplete external connection: %v", data)
				}
			} else if data["CXZ_TELEMETRY_DB_HOST"] != "cxz-telemetry-db" {
				t.Errorf("wrong bundled database: %v", data)
			}
			// The manager asks for no more than this of a running pod's size.
			resize := []string{}
			for _, rule := range objects["Role/cxz-manager"].Rules {
				if slices.Contains(rule.Resources, "pods/resize") {
					resize = append(resize, rule.Verbs...)
				}
			}
			if !slices.Equal(resize, []string{"patch"}) {
				t.Errorf("verbs on pods/resize: %v", resize)
			}
			password := ref{"cxz-manager", "telemetry-password"}
			if tc.path == "examples/external-clickhouse" {
				password = ref{"cxz-clickhouse", "password"}
			}
			if got := manager.env("CXZ_TELEMETRY_PASSWORD").From.Secret; got != password {
				t.Errorf("database password reference %v, want %v", got, password)
			}
		})
	}
}

// Put components on an installation the way an overlay does, in this order.
func overlay(t *testing.T, resource string, components ...string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// kustomize takes directories relative to the overlay only.
	relative := func(path string) string {
		path, err := filepath.Abs(path)
		if err != nil {
			t.Fatal(err)
		}
		if path, err = filepath.Rel(dir, path); err != nil {
			t.Fatal(err)
		}
		return path
	}
	text := "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\n"
	text += "resources:\n  - " + relative(resource) + "\ncomponents:\n"
	for _, name := range components {
		text += "  - " + relative("components/"+name) + "\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "kustomization.yaml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// Each component adds its own flags to the web container, whatever the order.
func TestWebComponentsCompose(t *testing.T) {
	if _, err := exec.LookPath("kubectl"); err != nil {
		t.Skip("kubectl is needed to render the Kubernetes overlays")
	}
	flags := map[string][]string{
		"attach":  {"--hub", "$(CXZ_HUB_ORIGIN)", "--hub-token-file", "/hub/token", "--hub-ca-file", "$(CXZ_HUB_CA_FILE)"},
		"ingress": {"--tls-proxy"},
		"tls":     {"--tls-cert", "/web-tls/tls.crt", "--tls-key", "/web-tls/tls.key"},
	}
	for _, tc := range []struct {
		resource   string
		components []string
	}{
		{"worker", []string{"ingress"}},
		{"worker", []string{"tls"}},
		{"base", []string{"clickhouse", "attach", "ingress"}},
		{"base", []string{"clickhouse", "ingress", "attach"}},
		{"base", []string{"attach", "tls"}},
		{"base", []string{"tls", "attach"}},
		// relay adds a container, which moves web in the list.
		{"worker", []string{"relay", "ingress"}},
		{"worker", []string{"ingress", "relay"}},
	} {
		t.Run(tc.resource+"+"+strings.Join(tc.components, "+"), func(t *testing.T) {
			var web container
			for _, c := range render(t, overlay(t, tc.resource, tc.components...))["Deployment/cxz-manager"].Spec.Template.Spec.Containers {
				if c.Name == "web" {
					web = c
				}
			}
			want := []string{"--state", "/var/lib/cxz", "-x", "_web-serve", "--listen", "0.0.0.0:7350", "--origin", "$(CXZ_WEB_ORIGIN)", "--access-token-file", "/web/token"}
			if tc.resource == "worker" {
				want = append(want, flags["attach"]...)
			}
			for _, name := range tc.components {
				want = append(want, flags[name]...)
			}
			if !slices.Equal(web.Args, want) {
				t.Errorf("web arguments\n got %q\nwant %q", web.Args, want)
			}
			if got := web.env("CXZ_WEB_ORIGIN").Value; got != "https://cxz.example" {
				t.Errorf("web origin %q", got)
			}
			if got := web.env("CXZ_HUB_ORIGIN").From.Secret; got != (ref{"cxz-hub", "origin"}) {
				t.Errorf("hub origin from %v", got)
			}
		})
	}
}

func TestHub(t *testing.T) {
	if _, err := exec.LookPath("kubectl"); err != nil {
		t.Skip("kubectl is needed to render the Kubernetes overlays")
	}
	for path, service := range map[string]string{"hub": "", "examples/hub": "LoadBalancer"} {
		t.Run(path, func(t *testing.T) {
			objects := render(t, path)
			containers := objects["Deployment/cxz-hub"].Spec.Template.Spec.Containers
			if len(containers) != 1 {
				t.Fatalf("containers: %+v", containers)
			}
			hub := containers[0]
			if !slices.Contains(hub.Args, "$(CXZ_HUB_ORIGIN)") || hub.env("CXZ_HUB_ORIGIN").Value != "https://cxz.example" {
				t.Errorf("unexpected origin: %+v", hub)
			}
			if !slices.Contains(hub.Args, "--tls-cert") || !slices.Contains(hub.Args, "--identity-file") {
				t.Errorf("expected a certificate and identity settings: %q", hub.Args)
			}
			if got := objects["Service/cxz-hub"].Spec.Type; got != service {
				t.Errorf("service type %q, want %q", got, service)
			}
		})
	}
}
