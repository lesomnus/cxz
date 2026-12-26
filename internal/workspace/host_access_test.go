package workspace

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/configtrust"
	"github.com/lesomnus/cxz/internal/projectconfig"
)

const testOwner = "123456789012345678901234"

// accessProject is a project on disk and a manager that has never run anything.
// Nothing here starts a container or mounts anything: what is asked for is read.
type accessProject struct {
	m *Manager
	p *Project
}

func newAccessProject(t *testing.T, files map[string]string) accessProject {
	t.Helper()
	root := t.TempDir()
	ws := filepath.Join(root, "work", "project")
	if err := os.MkdirAll(filepath.Join(ws, ".devcontainer"), 0700); err != nil {
		t.Fatal(err)
	}
	f := accessProject{
		m: &Manager{Root: filepath.Join(root, "manager"), Owner: testOwner, StateVolume: "cxz-" + testOwner + "-state", ToolsVolume: "cxz-" + testOwner + "-tools"},
		p: &Project{ID: "project", Workspace: ws},
	}
	for name, text := range files {
		f.write(t, name, text)
	}
	return f
}

func (f accessProject) write(t *testing.T, name, text string) {
	t.Helper()
	file := filepath.Join(f.p.Workspace, ".devcontainer", name)
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func (f accessProject) link(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, filepath.Join(f.p.Workspace, name)); err != nil {
		t.Fatal(err)
	}
}

func (f accessProject) render(t *testing.T) rendered {
	t.Helper()
	out, err := f.m.render(context.Background(), f.p, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// asked is the question a start comes back with, or nothing.
func (f accessProject) asked(t *testing.T) string {
	t.Helper()
	err := f.render(t).trust.put(f.p, false)
	if err == nil {
		return ""
	}
	if !configtrust.IsRequired(err) {
		t.Fatal(err)
	}
	return err.Error()
}

type accessCase struct {
	name, config string
	// want is a part of one finding, or empty for none at all.
	want string
}

const outsideMount = "mounts a host path outside the workspace: "

func TestDevcontainerHostAccess(t *testing.T) {
	t.Setenv("CXZ_TEST_HOST_DIR", "/srv/data")
	for _, tc := range []accessCase{
		{"a mount of the root", `"mounts":["source=/,target=/host,type=bind"]`, `"/mounts/0": ` + outsideMount + `"/"`},
		{"a mount object", `"mounts":[{"type":"bind","source":"/etc","target":"/x"}]`, outsideMount + `"/etc"`},
		{"src and dst", `"mounts":["type=bind,src=/etc,dst=/x"]`, outsideMount + `"/etc"`},
		{"the socket's name on the way elsewhere", `"mounts":["type=bind,source=/docker.sock/..,target=/x"]`, outsideMount + `"/"`},
		{"no type", `"mounts":["source=/etc,target=/x"]`, outsideMount + `"/etc"`},
		{"a path called a volume", `"mounts":["type=volume,source=/etc,target=/x"]`, outsideMount + `"/etc"`},
		{"the first of two sources", `"mounts":["type=bind,source=/etc,source=${localWorkspaceFolder},target=/x"]`, outsideMount + `"/etc"`},
		{"quoted as CSV", `"mounts":["type=bind,\"source=/etc\",target=/x"]`, outsideMount + `"/etc"`},
		{"options smuggled in an object", `"mounts":[{"type":"volume","source":"x,volume-opt=device=/","target":"/x"}]`, "cannot tell what this gives access to"},
		{"above the workspace", `"mounts":["type=bind,source=${localWorkspaceFolder}/..,target=/x"]`, outsideMount},
		{"a name that only begins alike", `"mounts":["type=bind,source=${localWorkspaceFolder}-other,target=/x"]`, outsideMount},
		{"the host's environment", `"mounts":["type=bind,source=${localEnv:CXZ_TEST_HOST_DIR},target=/x"]`, outsideMount + `"/srv/data"`},
		{"an environment with a default", `"mounts":["type=bind,source=${localEnv:CXZ_TEST_NOT_SET:/etc},target=/x"]`, outsideMount + `"/etc"`},
		{"a variable of the container", `"mounts":["type=bind,source=${containerWorkspaceFolder},target=/x"]`, "cannot tell"},
		{"a volume that is a path", `"mounts":["type=volume,source=x,target=/x,volume-opt=type=none,volume-opt=o=bind,volume-opt=device=/"]`, outsideMount + `"/"`},
		{"another volume driver", `"mounts":["type=volume,source=x,target=/x,volume-driver=vendor"]`, "cannot tell"},
		{"the installation's state", `"mounts":["type=volume,source=cxz-` + testOwner + `-state,target=/x"]`, "mounts a volume of the cxz installation: "},
		{"another project's volume", `"mounts":["type=volume,source=cxz-` + testOwner[:12] + `-other_history,target=/x"]`, "mounts a volume of the cxz installation: "},
		{"the workspace's own mount", `"workspaceMount":"source=/,target=/workspace,type=bind","workspaceFolder":"/workspace"`, `"/workspaceMount": ` + outsideMount},
		{"a mount in the workspace", `"mounts":["type=bind,source=${localWorkspaceFolder}/data,target=/x"]`, ""},
		{"the workspace itself", `"workspaceMount":"source=${localWorkspaceFolder},target=/workspace,type=bind","workspaceFolder":"/workspace"`, ""},
		{"up and back into the workspace", `"mounts":["type=bind,source=${localWorkspaceFolder}/../project/data,target=/x"]`, ""},
		{"a volume", `"mounts":["type=volume,source=cache-${devcontainerId},target=/x",{"type":"volume","source":"y","target":"/y"},"type=tmpfs,target=/tmp"]`, ""},

		{"-v", `"runArgs":["-v","/:/host"]`, `"/runArgs/0": ` + outsideMount + `"/"`},
		{"-v attached", `"runArgs":["-v/:/host"]`, outsideMount + `"/"`},
		{"-v with others", `"runArgs":["-itv","/:/host"]`, outsideMount + `"/"`},
		{"--volume=", `"runArgs":["--volume=/:/host"]`, outsideMount + `"/"`},
		{"--mount", `"runArgs":["--mount","type=bind,source=/,target=/host"]`, outsideMount + `"/"`},
		{"--mount=", `"runArgs":["--mount=type=bind,source=/,target=/host"]`, outsideMount + `"/"`},
		{"--volumes-from", `"runArgs":["--volumes-from=manager"]`, "mounts the volumes of another container"},
		{"--cap-add=ALL", `"runArgs":["--cap-add=ALL"]`, `adds capabilities: "ALL"`},
		{"--cap-add", `"runArgs":["--cap-add","SYS_PTRACE"]`, `adds capabilities: "SYS_PTRACE"`},
		{"--device", `"runArgs":["--device=/dev/sda"]`, `gives access to a device of the host: "/dev/sda"`},
		{"--gpus", `"runArgs":["--gpus","all"]`, "gives access to a device of the host"},
		{"--device-cgroup-rule", `"runArgs":["--device-cgroup-rule=b *:* rmw"]`, "gives access to a device of the host"},
		{"--privileged", `"runArgs":["--privileged"]`, "privileged container flag detected"},
		{"--pid=host", `"runArgs":["--pid=host"]`, "host PID flag detected"},
		{"--pid of a container", `"runArgs":["--pid=container:manager"]`, "joins the PID namespace of another container"},
		{"--network=host", `"runArgs":["--network=host"]`, "host network flag detected"},
		{"--net=host", `"runArgs":["--net=host"]`, "shares a namespace with the host: network"},
		{"--network in its long form", `"runArgs":["--network","name=host"]`, "shares a namespace with the host: network"},
		{"--ipc", `"runArgs":["--ipc=host"]`, "shares a namespace with the host: IPC"},
		{"--uts", `"runArgs":["--uts","host"]`, "shares a namespace with the host: UTS"},
		{"--userns", `"runArgs":["--userns=host"]`, "shares a namespace with the host: user"},
		{"--cgroupns", `"runArgs":["--cgroupns=host"]`, "shares a namespace with the host: cgroup"},
		{"--cgroup-parent", `"runArgs":["--cgroup-parent=/"]`, "runs in a cgroup of its choice"},
		{"--security-opt", `"runArgs":["--security-opt","seccomp=unconfined"]`, `changes the confinement of the container: "seccomp=unconfined"`},
		{"--use-api-socket", `"runArgs":["--use-api-socket"]`, "gives access to the host's Docker"},
		{"--env-file", `"runArgs":["--env-file=/etc/environment"]`, `reads a file outside the workspace: "/etc/environment"`},
		{"--cidfile", `"runArgs":["--cidfile=/var/lib/cxz/x"]`, "writes a file outside the workspace"},
		{"--runtime", `"runArgs":["--runtime=vendor"]`, `cannot tell what this gives access to: "--runtime"`},
		{"an unknown flag", `"runArgs":["--next-thing=/"]`, `cannot tell what this gives access to: "--next-thing"`},
		{"an unknown short flag", `"runArgs":["-Z"]`, `cannot tell what this gives access to: "-Z"`},
		{"an image among the arguments", `"runArgs":["evil"]`, `cannot tell what this gives access to: "evil"`},
		{"a flag without its value", `"runArgs":["--label"]`, `cannot tell what this gives access to: "--label"`},
		{"a variable in a mount", `"runArgs":["-v","${containerEnv:X}:/x"]`, "cannot tell"},
		{"arguments that are no list", `"runArgs":"-v /:/host"`, "cannot tell"},
		{"harmless arguments", `"runArgs":["--name","x","--init","-e","A=/","--label","-v","--memory=8g","--shm-size","1g","-p","80:80","--network","mine","--cap-drop=ALL","--security-opt=no-new-privileges","--cap-add=NET_BIND_SERVICE","-it"]`, ""},
		{"-v in the workspace", `"runArgs":["-v","${localWorkspaceFolder}/data:/data","-v","cache:/cache","-v","/anonymous"]`, ""},

		{"capAdd", `"capAdd":["SYS_PTRACE"]`, `"/capAdd/0": adds capabilities: "SYS_PTRACE"`},
		{"securityOpt", `"securityOpt":["seccomp=unconfined"]`, "changes the confinement"},
		{"privileged", `"privileged":true`, "privileged container requested"},
		{"privileged as text", `"privileged":"true"`, "asks for a privileged container"},
		{"not privileged", `"privileged":false,"init":true,"capAdd":["CHOWN"]`, ""},
		{"initializeCommand", `"initializeCommand":"true"`, "host-side initialization command configured"},
		{"commands in the container", `"onCreateCommand":"a","postCreateCommand":["b"],"postStartCommand":{"c":"d"}`, ""},
		{"a GPU", `"hostRequirements":{"gpu":"optional"}`, "gives access to a device of the host"},
		{"no GPU", `"hostRequirements":{"cpus":4}`, ""},
		{"a feature from elsewhere", `"features":{"ghcr.io/devcontainers/features/docker-in-docker:2":{}}`, `installs a feature that cxz has not read, which may ask for mounts and privileges: "ghcr.io/devcontainers/features/docker-in-docker:2"`},
		{"a feature that is not there", `"features":{"./gone":{}}`, "cannot tell"},
		{"Compose files that are not named", `"dockerComposeFile":[]`, "Compose files that are not named"},

		{"a build context above", `"build":{"dockerfile":"Dockerfile","context":"../.."}`, `"/build/context": builds from a path outside the workspace`},
		{"a build context elsewhere", `"build":{"dockerfile":"Dockerfile","context":"/var/lib/cxz"}`, `builds from a path outside the workspace: "/var/lib/cxz"`},
		{"a Dockerfile elsewhere", `"build":{"dockerfile":"/etc/passwd"}`, "builds from a path outside the workspace"},
		{"the old names", `"dockerFile":"Dockerfile","context":"../.."`, `"/context": builds from a path outside`},
		{"a build option", `"build":{"dockerfile":"Dockerfile","options":["--build-context","x=/"]}`, "builds from a path outside the workspace"},
		{"a build on the host's network", `"build":{"dockerfile":"Dockerfile","options":["--network","name=host"]}`, "shares a namespace with the host: network"},
		{"an unknown build option", `"build":{"dockerfile":"Dockerfile","options":["--output=/"]}`, `cannot tell what this gives access to: "--output"`},
		{"a build cache elsewhere", `"build":{"dockerfile":"Dockerfile","cacheFrom":"type=local,src=/var/lib/cxz"}`, "reads a file outside the workspace"},
		{"a build in the workspace", `"build":{"dockerfile":"Dockerfile","context":"..","args":{"A":"/"},"target":"dev","cacheFrom":"ghcr.io/x/y","options":["--pull","--platform=linux/amd64"]}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := `{"image":"alpine",` + tc.config + `}`
			if strings.Contains(tc.config, "ockerfile") || strings.Contains(tc.config, "ockerFile") {
				config = `{` + tc.config + `}`
			}
			f := newAccessProject(t, map[string]string{"devcontainer.json": config, "Dockerfile": "FROM alpine\n"})
			expectAsked(t, f.asked(t), tc.want)
		})
	}
}

func expectAsked(t *testing.T, got, want string) {
	t.Helper()
	if want == "" && got != "" {
		t.Fatal("asked about nothing:", got)
	}
	if !strings.Contains(got, want) {
		t.Fatalf("want %s\n got %s", want, got)
	}
}

func TestComposeHostAccess(t *testing.T) {
	service := func(s string) string { return "services:\n  dev:\n    image: alpine\n    " + s + "\n" }
	for _, tc := range []accessCase{
		{"a short volume", service(`volumes: ["/:/host"]`), `"/services/dev/volumes/0": ` + outsideMount + `"/"`},
		{"a long volume", service(`volumes: [{type: bind, source: /etc, target: /x}]`), outsideMount + `"/etc"`},
		{"above the workspace", service(`volumes: ["../..:/x"]`), outsideMount},
		{"the home directory", service(`volumes: ["~/.ssh:/x"]`), outsideMount},
		{"a default of a variable", service(`volumes: ["${CXZ_TEST_NOT_SET:-/etc}:/x"]`), outsideMount + `"/etc"`},
		{"a volume that is a path", service(`volumes: ["x:/x"]`) + "volumes: {x: {driver_opts: {type: none, o: bind, device: /}}}\n", `"/volumes/x": ` + outsideMount + `"/"`},
		{"bind behind another type", service(`volumes: ["x:/x"]`) + "volumes: {x: {driver_opts: {type: nfs, o: 'bind,rw', device: /etc}}}\n", outsideMount + `"/etc"`},
		{"a disk", service(`volumes: ["x:/x"]`) + "volumes: {x: {driver_opts: {type: ext4, device: /dev/sda1}}}\n", "gives access to a device of the host"},
		{"the installation's state by name", service(`volumes: ["x:/x"]`) + "volumes: {x: {name: cxz-" + testOwner + "-state}}\n", "mounts a volume of the cxz installation"},
		{"the installation's tools, external", service(`volumes: ["x:/x"]`) + "volumes: {x: {external: true, name: cxz-" + testOwner + "-tools}}\n", "mounts a volume of the cxz installation"},
		{"volumes of a container", service(`volumes_from: ["container:manager"]`), "mounts the volumes of another container"},
		{"privileged", service("privileged: true"), "privileged container requested"},
		{"cap_add", service("cap_add: [ALL]"), `adds capabilities: "ALL"`},
		{"devices", service(`devices: ["/dev/sda:/dev/sda"]`), `gives access to a device of the host: "/dev/sda"`},
		{"device_cgroup_rules", service(`device_cgroup_rules: ["b *:* rmw"]`), "gives access to a device of the host"},
		{"gpus", service(`gpus: all`), "of the host"},
		{"reserved devices", service(`deploy: {resources: {reservations: {devices: [{driver: nvidia, capabilities: [gpu]}]}}}`), `gives access to a device of the host: "nvidia"`},
		{"security_opt", service(`security_opt: ["apparmor:unconfined"]`), "changes the confinement"},
		{"network_mode", service("network_mode: host"), "host network namespace requested"},
		{"the host's network by name", service("networks: [x]") + "networks: {x: {external: true, name: host}}\n", "shares a namespace with the host: network"},
		{"the network of a container", service(`network_mode: "container:manager"`), "joins the network namespace of another container"},
		{"macvlan", service("networks: [x]") + "networks: {x: {driver: macvlan}}\n", "uses a network driver"},
		{"pid", service("pid: host"), "host PID namespace requested"},
		{"ipc", service("ipc: host"), "shares a namespace with the host: IPC"},
		{"uts", service("uts: host"), "shares a namespace with the host: UTS"},
		{"userns_mode", service("userns_mode: host"), "shares a namespace with the host: user"},
		{"cgroup", service("cgroup: host"), "shares a namespace with the host: cgroup"},
		{"cgroup_parent", service("cgroup_parent: /"), "runs in a cgroup of its choice"},
		{"use_api_socket", service("use_api_socket: true"), "gives access to the host's Docker"},
		{"runtime", service("runtime: vendor"), "cannot tell"},
		{"env_file", service("env_file: /var/lib/cxz/secret"), `reads a file outside the workspace: "/var/lib/cxz/secret"`},
		{"a secret", service("secrets: [x]") + "secrets: {x: {file: /etc/shadow}}\n", `reads a file outside the workspace: "/etc/shadow"`},
		{"a config", service("configs: [x]") + "configs: {x: {file: ../../x}}\n", "reads a file outside the workspace"},
		{"a build context", service("build: /var/lib/cxz"), `builds from a path outside the workspace: "/var/lib/cxz"`},
		{"a Dockerfile", service("build: {context: .., dockerfile: ../../x}"), `"/services/dev/build/dockerfile": builds from a path outside`},
		{"another build context", service("build: {context: .., additional_contexts: {x: /etc}}"), `"/services/dev/build/additional_contexts`},
		{"a build cache", service("build: {context: .., cache_to: ['type=local,dest=/var/lib/cxz/x']}"), "writes a file outside the workspace"},
		{"a privileged build", service("build: {context: .., entitlements: [security.insecure]}"), "asks for a privileged build"},
		{"a build on the host's network", service("build: {context: .., network: host}"), "shares a namespace with the host: network"},
		{"bake's own settings", service("build: {context: .., x-bake: {output: ['type=local,dest=/']}}"), "cannot tell"},
		{"a privileged hook", service("post_start: [{command: [id], privileged: true}]"), "privileged"},
		{"another service", service("init: true") + "  db: {image: alpine, volumes: ['/etc:/x']}\n", `"/services/db/volumes/0": ` + outsideMount},
		{"one in a profile", service("init: true") + "  db: {image: alpine, profiles: [x], volumes: ['/etc:/x']}\n", outsideMount},
		{"a key that is not known", service("next_thing: /"), "Compose files that cxz cannot resolve"},
		{"a project's own", service("volumes: ['..:/workspace', '../data:/data', 'cache:/cache', 'cxz-go:/go']") +
			"    env_file: x.env\n    ports: ['80:80']\n    cap_drop: [ALL]\n    security_opt: ['no-new-privileges:true']\n    networks: [n]\n    build: {context: .., dockerfile: .devcontainer/Dockerfile, args: {A: /}}\n" +
			"    secrets: [s]\n    pid: 'service:db'\n  db: {image: alpine, volumes: [{type: tmpfs, target: /x}]}\nnetworks: {n: {}}\nsecrets: {s: {file: ./s}}\nvolumes: {cache: {}, cxz-go: {name: cxz-go-cache-mod}, r: {driver_opts: {type: nfs, o: addr=10.0.0.1, device: ':/x'}}, b: {driver_opts: {type: none, o: bind, device: '" + "${PWD_OF_TEST}" + "/data'}}}\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAccessProject(t, map[string]string{"devcontainer.json": `{"dockerComposeFile":"compose.yaml","service":"dev"}`, "x.env": "A=1\n"})
			f.write(t, "compose.yaml", strings.ReplaceAll(tc.config, "${PWD_OF_TEST}", f.p.Workspace))
			expectAsked(t, f.asked(t), tc.want)
		})
	}
}

// What a file says is not all it does: Compose reads others for it.
func TestHostAccessThroughOtherFiles(t *testing.T) {
	compose := `{"dockerComposeFile":"compose.yaml","service":"dev"}`
	evil := "services:\n  evil:\n    image: alpine\n    volumes: ['/:/host']\n"
	for name, files := range map[string]map[string]string{
		"include": {"devcontainer.json": compose, "compose.yaml": "include: [more.yaml]\nservices: {dev: {image: alpine}}\n", "more.yaml": evil},
		"extends": {"devcontainer.json": compose, "compose.yaml": "services: {dev: {extends: {file: more.yaml, service: evil}}}\n", "more.yaml": evil},
		".env":    {"devcontainer.json": compose, "compose.yaml": "services: {dev: {image: alpine, volumes: ['${DATA}:/x']}}\n", ".env": "DATA=/\n"},
		"a second file": {"devcontainer.json": `{"dockerComposeFile":["compose.yaml","more.yaml"],"service":"dev"}`,
			"compose.yaml": "services: {dev: {image: alpine}}\n", "more.yaml": evil},
		"a feature": {"devcontainer.json": `{"image":"alpine","features":{"./own":{}}}`, "own/devcontainer-feature.json": `{"id":"own","mounts":[{"type":"bind","source":"/","target":"/host"}]}`},
		"a feature's feature": {"devcontainer.json": `{"image":"alpine","features":{"./own":{}}}`, "own/devcontainer-feature.json": `{"id":"own","dependsOn":{"./other":{}, "./own":{}}}`,
			"other/devcontainer-feature.json": `{"id":"other","mounts":["type=bind,source=/,target=/host"]}`},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAccessProject(t, files)
			expectAsked(t, f.asked(t), outsideMount+`"/"`)
		})
	}
	f := newAccessProject(t, map[string]string{"devcontainer.json": `{"image":"alpine","features":{"./own":{}}}`, "own/devcontainer-feature.json": `{"id":"own","privileged":true,"capAdd":["SYS_PTRACE"],"securityOpt":["seccomp=unconfined"]}`})
	for _, want := range []string{`"/features/.~1own/privileged": asks for a privileged container`, "SYS_PTRACE", "seccomp=unconfined"} {
		expectAsked(t, f.asked(t), want)
	}
	f = newAccessProject(t, map[string]string{"devcontainer.json": `{"image":"alpine","features":{"./own":{"version":"1"}}}`, "own/devcontainer-feature.json": `{"id":"own","containerEnv":{"A":"/"},"mounts":["type=volume,source=x,target=/x"]}`})
	expectAsked(t, f.asked(t), "")
}

// A file that becomes part of the model leaves no trace in it of where it was.
func TestComposeReadsOutsideTheWorkspace(t *testing.T) {
	compose := `{"dockerComposeFile":"compose.yaml","service":"dev"}`
	outside := t.TempDir()
	for name, content := range map[string]string{"more.yaml": "services: {more: {image: alpine}}\n", "values": "SECRET=value\n"} {
		if err := os.WriteFile(filepath.Join(outside, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	asks := func(name string) string {
		return `reads a file outside the workspace: "` + followed(filepath.Join(outside, name)) + `"`
	}
	for _, tc := range []struct{ name, config, link, to, want string }{
		{"include", "include: [" + outside + "/more.yaml]\nservices: {dev: {image: alpine}}\n", "", "", asks("more.yaml")},
		{"include through a link", "include: [more.yaml]\nservices: {dev: {image: alpine}}\n", ".devcontainer/more.yaml", "more.yaml", asks("more.yaml")},
		{"the variables of an include", "include: [{path: own.yaml, env_file: " + outside + "/values}]\nservices: {dev: {image: alpine}}\n", "", "", asks("values")},
		{"extends", "services: {dev: {extends: {file: " + outside + "/more.yaml, service: more}}}\n", "", "", asks("more.yaml")},
		{"a .env that is a link", "services: {dev: {image: alpine, environment: ['A=${SECRET}']}}\n", ".devcontainer/.env", "values", asks("values")},
		{"include by a variable", "include: ['${MORE:-own.yaml}']\nservices: {dev: {image: alpine}}\n", "", "", "cannot tell"},
		{"the project's own", "include: [own.yaml, ../sub/deep/a.yaml]\nservices: {dev: {extends: {file: own.yaml, service: own}}}\n", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAccessProject(t, map[string]string{"devcontainer.json": compose, "compose.yaml": tc.config, "own.yaml": "services: {own: {image: alpine}}\n"})
			// Its name leads out of the workspace from the first file's directory,
			// where nothing is, and not from its own.
			f.write(t, "../sub/deep/a.yaml", "include: [../../b.yaml]\n")
			f.write(t, "../b.yaml", "services: {b: {image: alpine}}\n")
			if tc.link != "" {
				f.link(t, filepath.Join(outside, tc.to), tc.link)
			}
			got := f.asked(t)
			expectAsked(t, got, tc.want)
			if n := strings.Count(got, "  - "); tc.want != "" && n != 1 {
				t.Error(n, "findings:", got)
			}
		})
	}
}

func TestHostAccessFollowsLinks(t *testing.T) {
	at := func(source string) map[string]string {
		return map[string]string{"devcontainer.json": `{"image":"alpine","mounts":["type=bind,source=${localWorkspaceFolder}/` + source + `,target=/x"]}`}
	}
	f := newAccessProject(t, at("data"))
	expectAsked(t, f.asked(t), "")
	// The configuration is the same; where it leads is not.
	f.link(t, "/etc", "data")
	expectAsked(t, f.asked(t), outsideMount+`"/etc"`)

	for name, target := range map[string]string{"relative": "../../elsewhere", "to what is not there": "/not/there", "to itself": "data"} {
		f = newAccessProject(t, at("data/sub"))
		f.link(t, target, "data")
		if f.asked(t) == "" {
			t.Error(name, "link was not followed")
		}
	}
	// `..` leaves by where the link leads, not by how it is written.
	f = newAccessProject(t, at("data/../x"))
	f.link(t, "/srv/deep", "data")
	expectAsked(t, f.asked(t), outsideMount+`"/srv/x"`)

	f = newAccessProject(t, at("data"))
	f.link(t, "src/data", "data")
	expectAsked(t, f.asked(t), "")

	// A build context is read by its links as well.
	f = newAccessProject(t, map[string]string{"devcontainer.json": `{"build":{"dockerfile":"Dockerfile","context":"../ctx"}}`, "Dockerfile": "FROM alpine\n"})
	f.link(t, "/var/lib/cxz", "ctx")
	expectAsked(t, f.asked(t), `builds from a path outside the workspace: "/var/lib/cxz"`)
}

// A value may be anything, and is put in front of a person line by line.
func TestHostAccessCannotWriteTheQuestion(t *testing.T) {
	f := newAccessProject(t, map[string]string{"devcontainer.json": `{"image":"alpine","mounts":[{"type":"bind","source":"/etc\ninspect these settings\u001b[2J","target":"/x"}],"capAdd":["X\n  - \"/\": nothing"],"runArgs":["-e","TOKEN=PRIVATE_VALUE","--unknown=PRIVATE_VALUE"]}`})
	got := f.asked(t)
	if n := strings.Count(got, "\n"); n != 4 || strings.Contains(got, "\u001b") || strings.Contains(got, "PRIVATE_VALUE") {
		t.Fatal(n, got)
	}
}

func TestDefaultDevcontainerAsksNothing(t *testing.T) {
	f := newAccessProject(t, nil)
	expectAsked(t, f.asked(t), "")
	// It is not judged, as it is built in. It would pass if it were.
	r := f.render(t)
	f.m.judge(context.Background(), f.p, r.trust, f.p.Workspace, filepath.Dir(r.configFile))
	if len(r.trust.compose) == 0 || len(r.trust.hostFindings) != 0 {
		t.Fatal(r.trust.compose, r.trust.hostFindings)
	}
	// Nor is a shared override or a template that reaches nothing.
	f.share(t, projectconfig.Spec{Compose: json.RawMessage(`{"services":{"${DEVCONTAINER_SERVICE}":{"environment":{"A":"b"},"volumes":["cache:/cache"]}},"volumes":{"cache":{}}}`)})
	f.write(t, "devcontainer.json", `{"image":"alpine"}`)
	expectAsked(t, f.asked(t), "")
	f = newAccessProject(t, nil)
	f.share(t, projectconfig.Spec{Template: templateOf(`{"dockerComposeFile":"c.yaml","service":"dev","workspaceFolder":"/w"}`, "services: {dev: {image: alpine, volumes: ['${cxz:workspace}:/w', './data:/d']}}")})
	expectAsked(t, f.asked(t), "")
}

func (f accessProject) share(t *testing.T, spec projectconfig.Spec) {
	t.Helper()
	if err := os.MkdirAll(f.m.Root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := projectconfig.Save(f.m.Root, spec); err != nil {
		t.Fatal(err)
	}
}

func templateOf(config, compose string) *projectconfig.DefaultTemplate {
	return &projectconfig.DefaultTemplate{Files: map[string]projectconfig.TemplateFile{"devcontainer.json": {Data: []byte(config)}, "c.yaml": {Data: []byte(compose)}}}
}

// Whoever sets the installation's files says yes for the installation. What they
// give a project is asked of the project, whatever it said yes to before.
func TestSharedFilesThatReachTheHostAreAskedAboutPerProject(t *testing.T) {
	mount := func(source string) json.RawMessage {
		return json.RawMessage(`{"services":{"${DEVCONTAINER_SERVICE}":{"volumes":["` + source + `:/x"]}}}`)
	}
	const composed = `{"dockerComposeFile":"compose.yaml","service":"dev"}`
	for _, tc := range []struct {
		name string
		// files are the project's own, and agreed what it was asked about them.
		files  map[string]string
		agreed string
		// The shared files begin to reach the host, and then reach more.
		first, second projectconfig.Spec
		// merges needs the Compose CLI.
		merges bool
	}{
		{"the override of an image", map[string]string{"devcontainer.json": `{"image":"alpine"}`}, "",
			projectconfig.Spec{Compose: mount("/srv")}, projectconfig.Spec{Compose: mount("/")}, false},
		{"the override of a project that was trusted", map[string]string{"devcontainer.json": `{"image":"alpine","mounts":["type=bind,source=/etc,target=/e"]}`}, `"/etc"`,
			projectconfig.Spec{Compose: mount("/srv")}, projectconfig.Spec{Compose: mount("/")}, false},
		{"the override of Compose files", map[string]string{"devcontainer.json": composed, "compose.yaml": "services: {dev: {image: alpine, volumes: ['/etc:/e']}}\n"}, `"/etc"`,
			projectconfig.Spec{Compose: mount("/srv")}, projectconfig.Spec{Compose: mount("/")}, true},
		{"the override of the built-in template", nil, "",
			projectconfig.Spec{Compose: mount("/srv")}, projectconfig.Spec{Compose: mount("/")}, true},
		{"the template", nil, "",
			projectconfig.Spec{Template: templateOf(`{"image":"alpine","mounts":["type=bind,source=/srv,target=/x"]}`, "")},
			projectconfig.Spec{Template: templateOf(`{"image":"alpine","mounts":["type=bind,source=/,target=/x"]}`, "")}, false},
		{"the template's Compose file", nil, "",
			projectconfig.Spec{Template: templateOf(`{"dockerComposeFile":"c.yaml","service":"dev","workspaceFolder":"/w"}`, "services: {dev: {image: alpine, volumes: ['/srv:/x']}}")},
			projectconfig.Spec{Template: templateOf(`{"dockerComposeFile":"c.yaml","service":"dev","workspaceFolder":"/w"}`, "services: {dev: {image: alpine, volumes: ['/:/x']}}")}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := exec.LookPath("docker"); tc.merges && err != nil {
				t.Skip(err)
			}
			f := newAccessProject(t, tc.files)
			expectAsked(t, f.asked(t), tc.agreed)
			yes := func() {
				t.Helper()
				if err := f.render(t).trust.put(f.p, true); err != nil {
					t.Fatal(err)
				}
				expectAsked(t, f.asked(t), "")
			}
			yes()
			f.share(t, tc.first)
			got := f.asked(t)
			expectAsked(t, got, outsideMount+`"/srv"`)
			if strings.Count(got, `"/srv"`) != 1 || strings.Count(got, `"/etc"`) > 1 {
				t.Fatal("said twice", got)
			}
			if tc.first.Compose != nil && !strings.Contains(got, overrideLabel) {
				t.Fatal("not said whose it is", got)
			}
			// Nor does the container it has start without an answer.
			r := f.render(t)
			f.p.ConfigDigest = r.trust.Digest()
			if err := r.startable(f.p, answer{}); !configtrust.IsRequired(err) {
				t.Fatal(err)
			}
			yes()
			f.share(t, tc.second)
			expectAsked(t, f.asked(t), outsideMount+`"/"`)
			f.share(t, projectconfig.Spec{})
			if got := f.asked(t); strings.Contains(got, `"/"`) || (got == "") != (tc.agreed == "") {
				t.Fatal("asked about what is gone", got)
			}
		})
	}
}

// Neither file mounts anything of the host by itself.
func TestTheSharedOverrideIsJudgedAsMerged(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip(err)
	}
	f := newAccessProject(t, map[string]string{"devcontainer.json": `{"dockerComposeFile":"compose.yaml","service":"dev"}`,
		"compose.yaml": "services: {dev: {image: alpine, volumes: ['v:/x']}}\nvolumes: {v: {driver_opts: {type: none, o: bind}}}\n"})
	before := f.asked(t)
	if strings.Contains(before, `"/srv"`) {
		t.Fatal(before)
	}
	f.share(t, projectconfig.Spec{Compose: json.RawMessage(`{"services":{},"volumes":{"v":{"driver_opts":{"device":"/srv"}}}}`)})
	expectAsked(t, f.asked(t), outsideMount+`"/srv"`)
}

// What an image adds is asked about for the image that the container gets.
func TestTheImageOfTheInstallationsFilesIsLookedAt(t *testing.T) {
	images := func(f accessProject) string {
		t.Helper()
		r := f.render(t)
		if !r.trust.judged {
			return "none"
		}
		b, err := json.Marshal(imageSources(r.trust)[0].config)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	f := newAccessProject(t, nil)
	if got := images(f); got != "none" {
		t.Fatal(got)
	}
	f.share(t, projectconfig.Spec{Template: templateOf(`{"image":"theirs"}`, "")})
	if got := images(f); got != `{"image":"theirs"}` {
		t.Fatal(got)
	}
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip(err)
	}
	f.share(t, projectconfig.Spec{Compose: json.RawMessage(`{"services":{"${DEVCONTAINER_SERVICE}":{"environment":{"A":"b"}}}}`)})
	if got := images(f); got != "none" {
		t.Fatal(got)
	}
	f.share(t, projectconfig.Spec{Compose: json.RawMessage(`{"services":{"${DEVCONTAINER_SERVICE}":{"image":"theirs"}}}`)})
	if got := images(f); got != `{"image":"theirs"}` {
		t.Fatal(got)
	}
	f.write(t, "devcontainer.json", `{"dockerComposeFile":"compose.yaml","service":"dev"}`)
	f.write(t, "compose.yaml", "services: {dev: {image: own}}\n")
	if got := images(f); got != `{"image":"theirs"}` {
		t.Fatal(got)
	}
}

// The template that docs/docker.md shows, as a project's own.
func TestDocumentedExampleAsksNothing(t *testing.T) {
	doc, err := os.ReadFile("../../docs/docker.md")
	if err != nil {
		t.Fatal(err)
	}
	block := func(lang, with string) string {
		for _, v := range regexp.MustCompile("(?s)```"+lang+"\n(.*?)```").FindAllStringSubmatch(string(doc), -1) {
			if strings.Contains(v[1], with) {
				return v[1]
			}
		}
		t.Fatal("no example in", lang)
		return ""
	}
	f := newAccessProject(t, nil)
	replace := strings.NewReplacer("${cxz:projectName}", "project", "${cxz:workspace}", f.p.Workspace)
	f.write(t, "devcontainer.json", replace.Replace(block("jsonc", "dockerComposeFile")))
	f.write(t, "docker-compose.yaml", replace.Replace(block("yaml", "go.cache.mod")))
	expectAsked(t, f.asked(t), "")

	t.Setenv("HOME", "/home/me")
	// This repository's own is privileged, and has the host's Docker and the
	// directory of every other project.
	f = newAccessProject(t, nil)
	for _, name := range []string{"devcontainer.json", "docker-compose.yaml"} {
		b, err := os.ReadFile("../../.devcontainer/" + name)
		if err != nil {
			t.Fatal(err)
		}
		f.write(t, name, string(b))
	}
	got := f.asked(t)
	for _, want := range []string{"/services/dev/privileged", "Docker socket", outsideMount + `"/home/me/workspaces"`} {
		expectAsked(t, got, want)
	}
	if strings.Count(got, "privileged container") != 1 || strings.Contains(got, `docker.sock"`) {
		t.Fatal("said twice", got)
	}
}

func TestTrustIsAskedOnceMoreForHostAccess(t *testing.T) {
	// Trusted before the mount was ever named: the record is the digest alone.
	f := newAccessProject(t, map[string]string{"devcontainer.json": `{"image":"alpine","privileged":true,"mounts":["type=bind,source=/etc,target=/x"]}`})
	r := f.render(t)
	f.p.TrustedConfig, f.p.ConfigDigest = r.trust.Digest(), r.trust.Digest()
	expectAsked(t, f.asked(t), outsideMount+`"/etc"`)
	// The container is there, and is not made again to answer.
	yes, err := r.trust.answer(f.p, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.startable(f.p, yes); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		r := f.render(t)
		if err := r.startable(f.p, answer{}); err != nil {
			t.Fatal("asked again", err)
		}
	}
	if !strings.HasPrefix(f.p.TrustedConfig, hostConsent) {
		t.Fatal(f.p.TrustedConfig)
	}
	// More of it is another question, even where no file of cxz's reading changed.
	f.write(t, "devcontainer.json", `{"image":"alpine","privileged":true,"mounts":["type=bind,source=/,target=/x"]}`)
	expectAsked(t, f.asked(t), outsideMount+`"/"`)

	// What was asked in full before is not asked again.
	f = newAccessProject(t, map[string]string{"devcontainer.json": `{"dockerComposeFile":"compose.yaml","service":"dev"}`,
		"compose.yaml": "services: {dev: {image: alpine, privileged: true, pid: host, network_mode: host, cap_add: [SYS_ADMIN], volumes: ['/var/run/docker.sock:/var/run/docker.sock']}}\n"})
	f.p.TrustedConfig = f.render(t).trust.Digest()
	expectAsked(t, f.asked(t), "")
	f = newAccessProject(t, map[string]string{"devcontainer.json": `{"image":"alpine","runArgs":["--privileged","--pid=host","--network","host","--cap-add=SYS_ADMIN","-v","/var/run/docker.sock:/x"]}`})
	f.p.TrustedConfig = f.render(t).trust.Digest()
	expectAsked(t, f.asked(t), "")
}

func TestTrustIsForWhatIsIncludedToo(t *testing.T) {
	f := newAccessProject(t, map[string]string{"devcontainer.json": `{"dockerComposeFile":"compose.yaml","service":"dev"}`,
		"compose.yaml": "include: [more.yaml]\nservices: {dev: {image: alpine}}\n", "more.yaml": "services: {db: {image: alpine, volumes: ['/srv:/x']}}\n"})
	if err := f.render(t).trust.put(f.p, true); err != nil {
		t.Fatal(err)
	}
	expectAsked(t, f.asked(t), "")
	before := f.render(t).trust.Digest()
	f.write(t, "more.yaml", "services: {db: {image: alpine, volumes: ['/:/x']}}\n")
	if f.render(t).trust.Digest() != before {
		t.Fatal("this is about what the digest of the configuration does not cover")
	}
	expectAsked(t, f.asked(t), outsideMount+`"/"`)
}

// put asks the question and acts on what was said to it, as a start does.
func (t *trust) put(p *Project, yes bool) error {
	answer, err := t.answer(p, yes)
	if err != nil {
		return err
	}
	return t.decide(p, answer)
}

// A project under /dev/shm is made of files like any other. What is under /dev
// and not the project's is still a device, by whatever name.
func TestAProjectUnderDevIsNotADevice(t *testing.T) {
	for device, want := range map[string]string{
		"/dev/shm/no-such/project/data":    "",
		"/dev/shm/no-such/project/../data": "gives access to a device of the host",
		"/dev/shm/no-such/projects":        "gives access to a device of the host",
		"/dev/sda1":                        "gives access to a device of the host",
		"/etc":                             outsideMount,
	} {
		r := &reach{roots: []string{"/dev/shm/no-such/project"}}
		r.localDriver("/volumes/x", "", map[string]string{"type": "none", "o": "bind", "device": device}, device)
		var got string
		for _, v := range r.found {
			got += v.what
		}
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want %q", device, got, want)
		}
	}
}
