package server

import (
	"context"
	"database/sql"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/payday/config"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/lesomnus/cxz/internal/observe"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/workspace"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/cxz/server/lifecycle"
)

const managersSecret = "ROOT-KEY-OF-THE-MANAGER"

// composeStandIn answers `docker compose config` with what Compose would have
// read: the files, and the env_file and label_file beside each. It says what it
// could not parse, as Compose does.
const composeStandIn = `#!/bin/sh
[ "$1" = compose ] || exit 0
read_file() {
	cat "$1" || exit 1
	local dir=$(dirname "$1") ref
	for ref in $(sed -n 's/^ *\(env_file\|label_file\|file\|include\): *//p' "$1" | tr -d '[]{}' | sed 's/path: //'); do
		case $ref in /*) ;; *) ref=$dir/$ref;; esac
		read_file "$ref"
	done
}
while [ $# -gt 0 ]; do
	if [ "$1" = -f ]; then
		shift
		read_file "$1"
	fi
	shift
done
`

// managerFiles is an installation as its clients meet it: every call goes
// through the handlers the Manager serves.
type managerFiles struct {
	projects      resource.ProjectServiceClient
	installation  resource.InstallationServiceClient
	state, work   string
	outside, root string
}

func newManagerFiles(t *testing.T) managerFiles {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := managerFiles{state: filepath.Join(base, "state"), root: filepath.Join(base, "work")}
	f.work = filepath.Join(f.root, "project")
	f.outside = filepath.Join(f.state, "hub", "ca.key")
	bin := filepath.Join(base, "bin")
	for _, dir := range []string{bin, filepath.Dir(f.outside), filepath.Join(f.work, ".devcontainer")} {
		if err = os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range map[string]string{f.outside: "KEY=" + managersSecret + "\n", filepath.Join(bin, "docker"): composeStandIn} {
		if err = os.WriteFile(name, []byte(text), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	registry, err := sql.Open("sqlite3", filepath.Join(base, "registry.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { registry.Close() })
	m, err := workspace.New(registry, f.state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	m.WorkspaceRoot, m.Owner = f.root, "0123456789abcdef01234567"
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(base, "manager.db") + "?_pragma=foreign_keys(1)", MaxOpenConns: 1}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	stack, err := lifecycle.Build(t.Context(), db, &Server{manager: m}, nil, lifecycle.Options{Manager: true})
	if err != nil {
		t.Fatal(err)
	}
	g := grpc.NewServer(servingOptions(t.Context(), observe.New(""))...)
	resource.RegisterServer(g, stack)
	registerInstallation(g, stack)
	listener := bufconn.Listen(1 << 20)
	go g.Serve(listener)
	t.Cleanup(g.Stop)
	conn, err := grpc.NewClient("passthrough:///fixture", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	f.projects, f.installation = resource.NewProjectServiceClient(conn), resource.NewInstallationServiceClient(conn)
	return f
}

func (f managerFiles) write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.work, ".devcontainer", name), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func (f managerFiles) link(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, filepath.Join(f.work, ".devcontainer", name)); err != nil {
		t.Fatal(err)
	}
}

func (f managerFiles) add(t *testing.T, config string) (*resource.Project, error) {
	t.Helper()
	return f.projects.Add(t.Context(), resource.ProjectAddRequest_builder{Workspace: f.work, Config: config}.Build())
}

// provisioned leaves what a start leaves: the configuration cxz passed on.
func (f managerFiles) provisioned(t *testing.T, id, config string) {
	t.Helper()
	dir := filepath.Join(f.state, "projects", id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "devcontainer.json"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
}

func (f managerFiles) render(t *testing.T) *resource.RenderDevcontainerReply {
	t.Helper()
	reply, err := f.installation.RenderDevcontainer(t.Context(), resource.RenderDevcontainerRequest_builder{Handle: &f.work}.Build())
	if err != nil {
		if strings.Contains(err.Error(), managersSecret) {
			t.Fatal("the refusal quotes the Manager's file:", err)
		}
		t.Fatal(err)
	}
	return reply
}

func disclosed(r *resource.RenderDevcontainerReply) string {
	var out strings.Builder
	out.WriteString(r.GetNote())
	for _, v := range r.GetFiles() {
		out.WriteString("\n" + v.GetName() + ": " + string(v.GetData()))
	}
	return out.String()
}

// What a project names as its configuration is read by the Manager, which can
// read far more than whoever asked. Its hub's keys are in reach of it.
func TestAConfigurationOutsideTheWorkspaceIsNotRead(t *testing.T) {
	for name, config := range map[string]func(*testing.T, managerFiles) string{
		"absolute": func(_ *testing.T, f managerFiles) string { return f.outside },
		"relative": func(*testing.T, managerFiles) string { return "../../state/hub/ca.key" },
		"link": func(t *testing.T, f managerFiles) string {
			f.link(t, f.outside, "own.json")
			return ".devcontainer/own.json"
		},
		"link to a directory": func(t *testing.T, f managerFiles) string {
			f.link(t, filepath.Dir(f.outside), "hub")
			return ".devcontainer/hub/ca.key"
		},
		"back out of a link": func(t *testing.T, f managerFiles) string {
			f.link(t, filepath.Join(f.state, "hub"), "hub")
			return f.work + "/.devcontainer/hub/../hub/ca.key"
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newManagerFiles(t)
			file := config(t, f)
			if _, err := f.add(t, file); status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "outside the project's workspace") {
				t.Error("Add took it:", err)
			}
			// A project from before that was refused, or one whose file was
			// replaced by a link since.
			p, err := f.add(t, "")
			if err != nil {
				t.Fatal(err)
			}
			yes := true
			_, err = f.projects.Start(t.Context(), resource.ProjectStartRequest_builder{Ref: resource.ProjectRef_builder{Id: p.GetId()}.Build(), Config: &file, TrustConfig: &yes}.Build())
			if status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "outside the project's workspace") || strings.Contains(err.Error(), managersSecret) {
				t.Error("Start took it:", err)
			}
			if got, err := f.projects.Get(t.Context(), resource.ProjectGetRequest_builder{Ref: resource.ProjectRef_builder{Id: p.GetId()}.Build()}.Build()); err != nil || got.GetConfig() != "" {
				t.Error("Start kept it:", got.GetConfig(), err)
			}
		})
	}
}

func TestRenderedFilesAreTheProjects(t *testing.T) {
	compose := `{"service":"dev","dockerComposeFile":["%s"]}`
	at := func(f managerFiles, name string) string { return filepath.Join(f.work, ".devcontainer", name) }
	for name, prepare := range map[string]func(*testing.T, managerFiles, string){
		"configuration": func(t *testing.T, f managerFiles, id string) {
			f.provisioned(t, id, `{"image":"x"}`)
			f.link(t, f.outside, "devcontainer.json")
		},
		"Compose file": func(t *testing.T, f managerFiles, id string) {
			f.provisioned(t, id, strings.Replace(compose, "%s", f.outside, 1))
		},
		"Compose file behind a link": func(t *testing.T, f managerFiles, id string) {
			f.link(t, f.outside, "compose.yaml")
			f.provisioned(t, id, strings.Replace(compose, "%s", at(f, "compose.yaml"), 1))
		},
		"the Manager's own record": func(t *testing.T, f managerFiles, id string) {
			record := filepath.Join(f.state, "projects", id, "runtime.json")
			f.provisioned(t, id, strings.Replace(compose, "%s", record, 1))
			if err := os.WriteFile(record, []byte(managersSecret), 0600); err != nil {
				t.Fatal(err)
			}
		},
		"env_file": func(t *testing.T, f managerFiles, id string) {
			f.write(t, "compose.yaml", "services:\n  dev:\n    image: x\n    env_file: "+f.outside+"\n")
			f.provisioned(t, id, strings.Replace(compose, "%s", at(f, "compose.yaml"), 1))
		},
		"env_file behind a link": func(t *testing.T, f managerFiles, id string) {
			f.link(t, f.outside, "own.env")
			f.write(t, "compose.yaml", "services:\n  dev:\n    image: x\n    env_file: own.env\n")
			f.provisioned(t, id, strings.Replace(compose, "%s", at(f, "compose.yaml"), 1))
		},
		"label_file": func(t *testing.T, f managerFiles, id string) {
			f.write(t, "compose.yaml", "services:\n  dev:\n    image: x\n    label_file: "+f.outside+"\n")
			f.provisioned(t, id, strings.Replace(compose, "%s", at(f, "compose.yaml"), 1))
		},
		"extends": func(t *testing.T, f managerFiles, id string) {
			f.write(t, "compose.yaml", "services:\n  dev:\n    extends:\n      service: dev\n      file: "+f.outside+"\n")
			f.provisioned(t, id, strings.Replace(compose, "%s", at(f, "compose.yaml"), 1))
		},
		"env_file of an included file": func(t *testing.T, f managerFiles, id string) {
			f.write(t, "compose.yaml", "include: [more.yaml]\nservices:\n  dev:\n    image: x\n")
			f.write(t, "more.yaml", "services:\n  other:\n    image: x\n    env_file: [{path: "+f.outside+"}]\n")
			f.provisioned(t, id, strings.Replace(compose, "%s", at(f, "compose.yaml"), 1))
		},
		"variables": func(t *testing.T, f managerFiles, id string) {
			f.link(t, f.outside, ".env")
			f.write(t, "compose.yaml", "services:\n  dev:\n    image: x\n    environment: ['A=${KEY}']\n    env_file: .env\n")
			f.provisioned(t, id, strings.Replace(compose, "%s", at(f, "compose.yaml"), 1))
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newManagerFiles(t)
			p, err := f.add(t, "")
			if err != nil {
				t.Fatal(err)
			}
			prepare(t, f, projectid.String(p.GetId()))
			got := disclosed(f.render(t))
			if strings.Contains(got, managersSecret) {
				t.Fatal("the Manager's file was given out:", got)
			}
			if !strings.Contains(got, "outside the project's workspace") {
				t.Fatal("nothing says what is missing:", got)
			}
		})
	}
}

// The view of the effective configuration, for a project that keeps to itself.
func TestRenderedFilesOfAnOrdinaryProject(t *testing.T) {
	f := newManagerFiles(t)
	f.write(t, "devcontainer.json", `{"service":"dev","dockerComposeFile":"compose.yaml"}`)
	f.write(t, "compose.yaml", "services:\n  dev:\n    image: x\n    env_file: ../project.env\n")
	if err := os.WriteFile(filepath.Join(f.work, "project.env"), []byte("OWN=value\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := f.add(t, ".devcontainer/devcontainer.json")
	if err != nil {
		t.Fatal(err)
	}
	id := projectid.String(p.GetId())
	own := filepath.Join(f.state, "projects", id, "compose.json")
	f.provisioned(t, id, `{"service":"dev","dockerComposeFile":["`+filepath.Join(f.work, ".devcontainer", "compose.yaml")+`","`+own+`"]}`)
	if err = os.WriteFile(own, []byte(`{"name":"cxz"}`), 0600); err != nil {
		t.Fatal(err)
	}
	r := f.render(t)
	var names []string
	for _, v := range r.GetFiles() {
		names = append(names, v.GetName())
	}
	if got := strings.Join(names, " "); got != "devcontainer.json source/devcontainer.json compose/01-compose.yaml compose/02-compose.json compose/resolved.yaml" || r.GetNote() != "" {
		t.Fatal(got, r.GetNote())
	}
	if last := string(r.GetFiles()[4].GetData()); !strings.Contains(last, "OWN=value") {
		t.Fatal("the merge lost the project's own env_file:", last)
	}
}

// A project that was never started has no files to show, and still an answer to
// where it stands.
func TestABriefRenderSaysWhereAProjectStands(t *testing.T) {
	f := newManagerFiles(t)
	if _, err := f.add(t, ""); err != nil {
		t.Fatal(err)
	}
	brief := func() *resource.RenderDevcontainerReply {
		reply, err := f.installation.RenderDevcontainer(t.Context(), resource.RenderDevcontainerRequest_builder{Handle: &f.work, Brief: new(true)}.Build())
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	if v := brief(); !v.GetDefaultTemplate() || v.HasOutdated() || len(v.GetFiles()) != 0 {
		t.Fatal(v)
	}
	f.write(t, "devcontainer.json", `{"image":"alpine"}`)
	if v := brief(); !v.HasDefaultTemplate() || v.GetDefaultTemplate() || v.HasOutdated() {
		t.Fatal(v)
	}
}
