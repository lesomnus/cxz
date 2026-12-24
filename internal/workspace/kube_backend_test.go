package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/kube"
	"github.com/lesomnus/cxz/internal/projectid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestKubeExecArgs(t *testing.T) {
	got := KubeExecArgs([]string{"-it", "--user", "vscode", "-w", "/w", "-e", "TERM=x", "pod", "sh", "-c", "echo -i"})
	want := []string{"-i", "-t", "--user", "vscode", "--workdir", "/w", "--env", "TERM=x", "pod", "sh", "-c", "echo -i"}
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
}

func kubeManager(t *testing.T, handler http.Handler) *Manager {
	t.Helper()
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err = db.Exec(`CREATE TABLE projects(id TEXT PRIMARY KEY,data BLOB NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	m := &Manager{DB: db, Root: t.TempDir(), Owner: strings.Repeat("o", 24)}
	m.kubeSettings = KubeSettings{Image: "base", User: "vscode", Storage: "20Gi", ToolsImage: "cxz:test", ImagePullPolicy: "IfNotPresent", ReadyTimeout: "1s", Requests: map[string]string{"cpu": "1"}}
	if handler != nil {
		srv := httptest.NewTLSServer(handler)
		t.Cleanup(srv.Close)
		ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
		if m.kube, err = kube.New(kube.Config{Server: srv.URL, CA: ca, Namespace: "ns", Token: "t"}); err != nil {
			t.Fatal(err)
		}
	} else if m.kube, err = kube.New(kube.Config{Server: "https://unused", Namespace: "ns"}); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestKubeRegister(t *testing.T) {
	m := kubeManager(t, nil)
	ctx := context.Background()
	for _, bad := range []string{"Demo", "has space", "-x", strings.Repeat("a", 41), "/workspaces/x"} {
		if _, err := m.kubeRegister(ctx, bad, ""); err == nil {
			t.Errorf("%q accepted as a project name", bad)
		}
	}
	p, err := m.kubeRegister(ctx, "web", `{"image":"node:24","storage":"5Gi","limits":{"memory":"2Gi"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if p.Workspace != p.ID || p.RemoteWorkspace != KubernetesWorkspace || p.Kube.Image != "node:24" || p.Kube.Storage != "5Gi" || p.Token == "" {
		t.Fatalf("%+v", p)
	}
	again, err := m.kubeRegister(ctx, "web", "")
	if err != nil || again.ID != p.ID {
		t.Fatal("registering a name twice made another project", err)
	}
	q, err := m.kubeRegister(ctx, "api", "golang:1.27")
	if err != nil || q.Kube.Image != "golang:1.27" {
		t.Fatal(q, err)
	}
	y, err := m.kubeRegister(ctx, "yaml", `---
image: node:24
user: hypnos
requests: { cpu: "1" }
pod_templates: [gpu]
pod_template:
  spec:
    nodeSelector:
      disk: ssd
`)
	if err != nil {
		t.Fatal(err)
	}
	if y.Kube.Image != "node:24" || y.Kube.User != "hypnos" || y.Kube.Requests["cpu"] != "1" ||
		!reflect.DeepEqual(y.Kube.PodTemplates, []string{"gpu"}) ||
		!reflect.DeepEqual(y.Kube.PodTemplate, map[string]any{
			"spec": map[string]any{"nodeSelector": map[string]any{"disk": "ssd"}},
		}) {
		t.Fatalf("unexpected YAML settings: %+v", y.Kube)
	}
	for _, bad := range []string{
		"image: [",
		"image: node:24\n---\nimage: alpine",
		"imgae: node:24",
		"requests: {cpu: 1}",
		"pod_template: {kind: PodTemplate}",
	} {
		if _, err := m.kubeRegister(ctx, "invalid", bad); err == nil {
			t.Errorf("accepted invalid settings %q", bad)
		}
	}
	if image, user, storage, requests, limits := m.kubeProject(p); image != "node:24" || user != "vscode" || storage != "5Gi" || requests["cpu"] != "1" || limits["memory"] != "2Gi" {
		t.Fatal(image, user, storage, requests, limits)
	}
}

func TestKubeRegisterSharedMountPath(t *testing.T) {
	m := kubeManager(t, nil)
	ctx := t.Context()
	legacy := &Project{
		ID: projectid.New(), Name: "legacy", Workspace: "/workspaces/legacy",
		RemoteWorkspace: "/workspaces/legacy", Kube: &KubeProject{},
	}
	if err := m.save(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	first, err := m.Register(ctx, KubernetesWorkspace, "node:24")
	if err != nil {
		t.Fatal(err)
	}
	second, err := m.Register(ctx, KubernetesWorkspace, "golang:1.27")
	if err != nil {
		t.Fatal(err)
	}
	if first.Id == second.Id || first.Workspace != first.Id || second.Workspace != second.Id ||
		first.RemoteWorkspace != "/workspace" || second.RemoteWorkspace != "/workspace" {
		t.Fatalf("expected two projects with one mount path: %+v, %+v", first, second)
	}
	for _, p := range []*api.Project{first, second} {
		again, err := m.Register(ctx, p.Id, "")
		if err != nil || again.Id != p.Id {
			t.Fatalf("could not find %s again: %v", p.Id, err)
		}
		registered, err := m.resolve(ctx, p.Id)
		if err != nil || registered.kubeImageRepository("registry/cxz") != "registry/cxz/"+p.Id {
			t.Fatalf("image repository does not use %s: %+v (%v)", p.Id, registered, err)
		}
	}
	old, err := m.Register(ctx, legacy.Name, "")
	if err != nil || old.Id != legacy.ID || old.RemoteWorkspace != legacy.RemoteWorkspace {
		t.Fatalf("legacy project changed: %+v (%v)", old, err)
	}
	if got := legacy.kubeImageRepository("registry/cxz"); got != "registry/cxz/legacy" {
		t.Fatalf("legacy image repository changed: %s", got)
	}
}

func TestKubePodObject(t *testing.T) {
	m := kubeManager(t, nil)
	p, err := m.kubeRegister(t.Context(), KubernetesWorkspace, "node:24")
	if err != nil {
		t.Fatal(err)
	}
	spec, err := m.kubeSpec(p)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(m.kubePodObject(p, spec, "node:24", "vscode", map[string]string{"cpu": "1"}, nil))
	var pod struct {
		Metadata struct {
			Name   string
			Labels map[string]string
		}
		Spec struct {
			ShareProcessNamespace bool `json:"shareProcessNamespace"`
			InitContainers        []struct {
				Name, Image string
				Command     []string
			} `json:"initContainers"`
			Containers []struct {
				Image        string
				Command      []string
				WorkingDir   string `json:"workingDir"`
				Env          []map[string]string
				VolumeMounts []map[string]any `json:"volumeMounts"`
				Resources    map[string]map[string]string
			}
			Volumes []map[string]any
		}
	}
	if err = json.Unmarshal(b, &pod); err != nil {
		t.Fatal(err)
	}
	if pod.Metadata.Name != "cxz-oooooooooooo-"+p.ID || pod.Metadata.Labels["cxz.owner"] != m.Owner || pod.Metadata.Labels["cxz.project"] != p.ID || !pod.Spec.ShareProcessNamespace {
		t.Fatalf("%+v", pod.Metadata)
	}
	tools, prepare := pod.Spec.InitContainers[0], pod.Spec.InitContainers[1]
	if tools.Image != "cxz:test" || strings.Join(tools.Command, " ") != "cxz _kube-prepare --copy-self /mnt/tools --copy /usr/local/bin/buildctl" {
		t.Fatal("tools", tools)
	}
	if prepare.Image != "node:24" || strings.Join(prepare.Command, " ") != "/mnt/tools/cxz _kube-prepare --runtime /cxz/runtime/runtime.json --own vscode /mnt/state/runtime.json /mnt/state /mnt/tools /mnt/workspace" {
		t.Fatal("prepare", prepare)
	}
	main := pod.Spec.Containers[0]
	if main.Image != "node:24" || strings.Join(main.Command, " ") != "/cxz/tools/cxz _run-as --user vscode --workdir /workspace -- /cxz/tools/cxz --state /cxz/state/data _project" || main.WorkingDir != "/workspace" || main.Resources["requests"]["cpu"] != "1" {
		t.Fatal("runtime", main)
	}
	mounts := map[string]string{}
	for _, v := range main.VolumeMounts {
		sub, _ := v["subPath"].(string)
		mounts[v["mountPath"].(string)] = v["name"].(string) + ":" + sub
	}
	want := map[string]string{"/cxz/state": "project:state", "/cxz/tools": "project:tools", "/workspace": "project:workspace", "/cxz/secrets": "secrets:", "/cxz/assets": "assets:"}
	if !reflect.DeepEqual(mounts, want) {
		t.Fatal(mounts)
	}
	env := map[string]string{}
	for _, e := range main.Env {
		env[e["name"]] = e["value"]
	}
	if env["CXZ_STATE"] != "/cxz/state/data" || env["CXZ_PROJECT_ID"] != p.ID {
		t.Fatal(env)
	}
	// Without a user the image's own runs it, and nothing is handed over.
	b, _ = json.Marshal(m.kubePodObject(p, spec, "node:24", "", nil, nil))
	json.Unmarshal(b, &pod)
	if strings.Join(pod.Spec.Containers[0].Command, " ") != "/cxz/tools/cxz --state /cxz/state/data _project" || strings.Contains(strings.Join(pod.Spec.InitContainers[1].Command, " "), "--own") {
		t.Fatal(pod.Spec.Containers[0].Command, pod.Spec.InitContainers[1].Command)
	}
}

func TestKubeProjectsAndOwnership(t *testing.T) {
	failList := false
	pods := []map[string]any{
		{"metadata": map[string]any{"name": "cxz-oooooooooooo-run", "labels": map[string]string{"cxz.owner": strings.Repeat("o", 24), "cxz.project": "run"}}, "status": map[string]any{"phase": "Running", "podIP": "10.0.0.9", "containerStatuses": []any{map[string]any{"name": "runtime", "ready": true}}}},
		{"metadata": map[string]any{"name": "cxz-oooooooooooo-boot", "labels": map[string]string{"cxz.owner": strings.Repeat("o", 24), "cxz.project": "boot"}}, "status": map[string]any{"phase": "Pending"}},
		{"metadata": map[string]any{"name": "cxz-oooooooooooo-theirs", "labels": map[string]string{"cxz.owner": "someone-else", "cxz.project": "theirs"}}, "status": map[string]any{"phase": "Running", "podIP": "10.0.0.8", "containerStatuses": []any{map[string]any{"name": "runtime", "ready": true}}}},
	}
	m := kubeManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/pods") {
			if failList {
				http.Error(w, "unavailable", 503)
				return
			}
			if r.URL.Query().Get("labelSelector") != "cxz.owner="+strings.Repeat("o", 24) {
				http.Error(w, "unfiltered list", 400)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"items": pods[:2]})
			return
		}
		for _, pod := range pods {
			if strings.HasSuffix(r.URL.Path, "/"+pod["metadata"].(map[string]any)["name"].(string)) {
				json.NewEncoder(w).Encode(pod)
				return
			}
		}
		w.WriteHeader(404)
		w.Write([]byte(`{"reason":"NotFound","message":"not found"}`))
	}))
	ctx := context.Background()
	all := []*Project{{ID: "1", StorageID: "run"}, {ID: "2", StorageID: "boot"}, {ID: "3", StorageID: "none"}}
	list, err := m.kubeProjects(ctx, all)
	if err != nil {
		t.Fatal(err)
	}
	states := []string{list.Projects[0].State, list.Projects[1].State, list.Projects[2].State}
	if strings.Join(states, ",") != "running,stopped,absent" {
		t.Fatal(states)
	}
	if addr, err := m.kubeAddress(ctx, all[0]); err != nil || addr != "10.0.0.9:7348" {
		t.Fatal(addr, err)
	}
	if _, err = m.kubeAddress(ctx, all[1]); err == nil {
		t.Fatal("a pod that is not ready was given an address")
	}
	if _, err = m.kubeAddress(ctx, &Project{ID: "4", StorageID: "theirs"}); err == nil || !strings.Contains(err.Error(), "not owned") {
		t.Fatal("a pod with another owner's labels was used", err)
	}
	failList = true
	if list, err = m.kubeProjects(ctx, all); err != nil || list.Projects[0].State != "unknown" {
		t.Fatal("a failed look was reported as an observation", list, err)
	}
}

func TestKubeBuildSettings(t *testing.T) {
	for _, bad := range []string{"", "/etc/passwd", "..", "../x", "a/../../x"} {
		if _, err := workspacePath(bad); err == nil {
			t.Errorf("%q accepted as a workspace path", bad)
		}
	}
	if p, err := workspacePath("./.devcontainer//Dockerfile"); err != nil || p != ".devcontainer/Dockerfile" {
		t.Fatal(p, err)
	}
	ctx := context.Background()
	docker := &Manager{}
	if _, err := docker.BuildProject(ctx, &api.BuildProjectInput{Workspace: "x"}); err == nil || !strings.Contains(err.Error(), "Kubernetes") {
		t.Fatal("a Docker manager offered to build", err)
	}
	m := kubeManager(t, nil)
	if _, err := m.BuildProject(ctx, &api.BuildProjectInput{Workspace: "x"}); err == nil || !strings.Contains(err.Error(), "build.buildkit") {
		t.Fatal("building without a builder was not explained", err)
	}
	p := &Project{ID: "id", StorageID: "sid", RemoteWorkspace: "/workspaces/web", Kube: &KubeProject{Image: "node:24", Built: "registry/x/web@sha256:abc"}}
	if image, _, _, _, _ := m.kubeProject(p); image != "registry/x/web@sha256:abc" {
		t.Fatal("a built image did not take precedence", image)
	}
	m.kubeSettings.Build = KubeBuild{BuildKit: "tcp://b:1234", Registry: "r/x", AuthSecret: "pull"}
	spec, err := m.kubeSpec(p)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(m.kubePodObject(p, spec, "img", "vscode", nil, nil))
	var pod struct {
		Spec struct {
			ImagePullSecrets []map[string]string `json:"imagePullSecrets"`
			Containers       []struct {
				VolumeMounts []map[string]any `json:"volumeMounts"`
			}
			Volumes []map[string]any
		}
	}
	json.Unmarshal(b, &pod)
	if len(pod.Spec.ImagePullSecrets) != 1 || pod.Spec.ImagePullSecrets[0]["name"] != "pull" {
		t.Fatal("pods do not pull with the registry credential", pod.Spec.ImagePullSecrets)
	}
	found := false
	for _, v := range pod.Spec.Containers[0].VolumeMounts {
		if v["mountPath"] == "/cxz/registry" && v["readOnly"] == true {
			found = true
		}
	}
	if !found {
		t.Fatal("the registry credential is not where a build looks for it")
	}
}

func TestKubeRegisterRefusesDevcontainer(t *testing.T) {
	m := kubeManager(t, nil)
	for config, want := range map[string][]string{
		`{"image":"x","features":{},"postCreateCommand":"make"}`: {
			`not supported by a Kubernetes project: "features"`, "bake the features into the image", `"postCreateCommand"`, "do the work in the image, or from a session"},
		"image: x\nfeatures: {}":                                 {`"features"`, "bake the features into the image"},
		"{\n  // comments\n  \"runArgs\": [\"--gpus\"],\n}":      {`"runArgs"`, `set "requests" and "limits"`},
		`{"dockerComposeFile":"compose.yaml"}`:                   {`"dockerComposeFile"`, "run other services separately"},
		`{"build":{"dockerfile":"Dockerfile","args":{"A":"1"}}}`: {`"build"`, `name it with "image"`},
		`{"hostRequirements":{"cpus":4}}`:                        {`"hostRequirements"`, `set "requests" and "limits"`},
		`{"image":"x","remoteUser":"node"}`:                      {`"remoteUser"`, `set "user"`},
		`{"image":"x","containerEnv":{"A":"1"}}`:                 {`"containerEnv"`, `"pod_template"`},
		`{"image":"x","customizations":{}}`:                      {"unknown field", "customizations"},
		".devcontainer/devcontainer.json":                        {`".devcontainer/devcontainer.json" is a file path, not an image`, "name a prebuilt image instead"},
		"/work/.devcontainer.json":                               {"is a file path"},
		"devcontainer.json":                                      {"is a file path"},
		"docker/Dockerfile":                                      {"is a file path"},
		`{"image":"./compose.yaml"}`:                             {"is a file path"},
	} {
		_, err := m.kubeRegister(t.Context(), "bad", config)
		if err == nil {
			t.Errorf("accepted %s", config)
			continue
		}
		for _, s := range want {
			if !strings.Contains(err.Error(), s) {
				t.Errorf("%s: %q does not say %q", config, err, s)
			}
		}
	}
	// The same words as cxz's own settings, and images that resemble files.
	for _, config := range []string{
		`{"build":{"dockerfile":".devcontainer/Dockerfile","context":"."}}`,
		"registry.example:5000/team/node:24", "example.com/app@sha256:abc", "tools:v1.json",
	} {
		if _, err := parseKubeProject(config); err != nil {
			t.Errorf("%s: %v", config, err)
		}
	}
}

func TestKubeStartRefusesDevcontainer(t *testing.T) {
	m := kubeManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("asked the cluster: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(500)
	}))
	ctx := t.Context()
	features := `{"image":"x","features":{}}`
	if _, err := m.StartContainer(ctx, &api.ProjectRequest{Workspace: "new", Config: features}); err == nil || !strings.Contains(err.Error(), `"features"`) {
		t.Fatal(err)
	}
	if _, err := m.resolve(ctx, "new"); err == nil {
		t.Fatal("a refused project was registered")
	}
	if _, err := m.kubeRegister(ctx, "web", "node:24"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartContainer(ctx, &api.ProjectRequest{Workspace: "web", Config: features}); err == nil || !strings.Contains(err.Error(), `"features"`) {
		t.Fatal("an existing project's unsupported configuration was ignored", err)
	}
	// One an earlier manager registered with the path as its image.
	old := &Project{ID: projectid.New(), Name: "old", RemoteWorkspace: KubernetesWorkspace, Kube: &KubeProject{Image: ".devcontainer/devcontainer.json"}}
	old.Workspace = old.ID
	if err := m.save(ctx, old); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartContainer(ctx, &api.ProjectRequest{Workspace: old.ID}); err == nil || !strings.Contains(err.Error(), "is a file path") {
		t.Fatal(err)
	}
}

func TestSharedEngineOnKubernetes(t *testing.T) {
	m := kubeManager(t, nil)
	ctx := t.Context()
	dind := &api.EngineSpec{Mode: "dind", Image: "docker:29-dind"}
	for name, call := range map[string]func() error{
		"save":         func() error { _, err := m.SaveEngine(ctx, &api.SaveEngineInput{Spec: dind}); return err },
		"save default": func() error { _, err := m.SaveEngine(ctx, &api.SaveEngineInput{}); return err },
		"start":        func() error { _, err := m.StartEngine(ctx, &api.StartEngineInput{Spec: dind}); return err },
		"start saved":  func() error { _, err := m.StartEngine(ctx, &api.StartEngineInput{}); return err },
		"stop":         func() error { _, err := m.StopEngine(ctx, &api.Empty{}); return err },
		"prune":        func() error { _, err := m.PruneEngine(ctx, &api.Empty{}); return err },
		"status":       func() error { _, err := m.EngineStatus(ctx, &api.Empty{}); return err },
		"info":         func() error { _, err := m.GetEngineInfo(ctx, &api.Empty{}); return err },
	} {
		err := call()
		if status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "not available on Kubernetes") || !strings.Contains(err.Error(), "docker.mode to off") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := m.SaveEngine(ctx, &api.SaveEngineInput{Spec: &api.EngineSpec{Mode: "off"}}); err != nil {
		t.Fatal("turning the engine off was refused", err)
	}
}
