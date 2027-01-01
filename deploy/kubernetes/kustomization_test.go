package kubernetes_test

import (
	"bytes"
	"io"
	"os"
	"os/exec"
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
	Startup   *probe `yaml:"startupProbe"`
	Readiness *probe `yaml:"readinessProbe"`
	Liveness  *probe `yaml:"livenessProbe"`
}
type probe struct {
	TCP  struct{ Port string }       `yaml:"tcpSocket"`
	HTTP struct{ Path, Port string } `yaml:"httpGet"`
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
		NotReady bool `yaml:"publishNotReadyAddresses"`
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
		ca                        string
	}{
		{path: "standalone"},
		{path: "worker", attach: true},
		{path: "examples/private-ca", attach: true, ca: "/hub/ca.crt"},
		{path: "examples/external-clickhouse", attach: true, externalDB: true},
		{path: "examples/alice", externalDB: true, relay: true},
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
			if manager.Readiness == nil || manager.Readiness.TCP.Port != "broker" || web.Startup == nil || web.Startup.TCP.Port != "web" {
				t.Error("rollout status must wait for the manager's broker and the gateway")
			}
			// What project pods dial once must not wait for the next probe.
			for name, want := range map[string]bool{"cxz-broker": true, "cxz-telemetry": true, "cxz-web": false} {
				if service, ok := objects["Service/"+name]; !ok || service.Spec.NotReady != want {
					t.Errorf("%s publishes an unready pod: %t, want %t", name, service.Spec.NotReady, want)
				}
			}
			// It waits for good without a database, and must not hold the pod.
			if c := containers["collector"]; c.Startup != nil || c.Readiness != nil || c.Liveness != nil {
				t.Error("the collector must have no probe")
			}
			if db := objects["Deployment/cxz-telemetry-db"].Spec.Template.Spec.Containers; !tc.externalDB && (len(db) != 1 || db[0].Readiness == nil || db[0].Readiness.HTTP != struct{ Path, Port string }{"/ping", "http"}) {
				t.Error("rollout status must wait for the bundled database")
			}
			if slices.Contains(web.Args, "--hub") != tc.attach || web.env("CXZ_HUB_CA_FILE").Value != tc.ca {
				t.Errorf("unexpected attachment configuration: %+v", web)
			}
			if tc.attach && (web.env("CXZ_HUB_ORIGIN").From.Secret != (ref{"cxz-hub", "origin"}) || !slices.Contains(web.Args, "/hub/token")) {
				t.Error("expected hub origin and attachment credential from cxz-hub")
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
