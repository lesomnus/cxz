package webui

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/cxz/internal/assets"
	"github.com/lesomnus/cxz/internal/attachmenthttp"
	"github.com/lesomnus/cxz/internal/configeditor"
	"github.com/lesomnus/cxz/internal/configtrust"
	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/editor"
	"github.com/lesomnus/cxz/internal/filemap"
	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/hubstore"
	"github.com/lesomnus/cxz/internal/hubtest"
	"github.com/lesomnus/cxz/internal/hubupdate"
	"github.com/lesomnus/cxz/internal/modeldefault"
	"github.com/lesomnus/cxz/internal/projectconfig"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/publicfetch/fetchtest"
	"github.com/lesomnus/cxz/internal/resourceid"
	"github.com/lesomnus/cxz/internal/workspace"
	"github.com/lesomnus/cxz/resource"
)

// Opt-in fixture for Playwright: no Docker, credentials or paid agents.
func TestBrowserFixture(t *testing.T) {
	if os.Getenv("CXZ_WEB_FIXTURE") != "1" {
		t.Skip("Playwright fixture")
	}
	ln := bufconn.Listen(1 << 20)
	g := grpc.NewServer()
	f := &browserFixture{assetRoot: t.TempDir()}
	setupTranscriptReplay(t, f)
	resource.RegisterProjectServiceServer(g, &fixtureProjects{probe: os.Getenv("CXZ_EDITOR_PROBE_CONTAINER")})
	resource.RegisterAccountServiceServer(g, fixtureAccounts{})
	resource.RegisterSessionServiceServer(g, f)
	resource.RegisterNotificationServiceServer(g, fixtureNotifications{})
	resource.RegisterInstallationServiceServer(g, newFixtureInstallation(t))
	library := newNodeSkills(t)
	library.fetcher = fetchtest.Serve(t, serveFixtureSkill)
	resource.RegisterSkillServiceServer(g, fixtureSkills{library})
	resource.RegisterSkillActivationServiceServer(g, fixtureActivations{nodeSkills: library})
	f.mcp = registerFixtureMcp(t, g)
	go g.Serve(ln)
	defer g.Stop()
	conn, err := grpc.NewClient("passthrough:///fixture", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return ln.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// The plaintext variant is the desktop path, and what it has to prove is a
	// browser question: that Chrome gives http://127.0.0.1 a secure context and
	// so accepts the __Host- session cookie there. Only a browser can answer it.
	c := Config{Listen: "127.0.0.1:18081", Origin: "https://127.0.0.1:18081", Certificate: "fixture", Key: "fixture", Token: strings.Repeat("a", 32)}
	if os.Getenv("CXZ_WEB_FIXTURE_PLAINTEXT") == "1" {
		c = Config{Listen: "127.0.0.1:18082", Origin: "http://127.0.0.1:18082", Token: strings.Repeat("a", 32)}
	}
	// A hub of several people, with its one built-in administrator.
	if os.Getenv("CXZ_WEB_FIXTURE_HUB") == "1" {
		c = Config{Listen: "127.0.0.1:18083", Origin: "http://127.0.0.1:18083", Token: strings.Repeat("a", 32), Identity: &Identity{TokenLogin: true}}
	}
	editor := fixtureEditor(t)
	c.ConfigurationEditor = editor
	c.Host = fixtureHost(t, editor)
	// A hub that leaves it off, as every gateway does by itself.
	c.HostChanges = c.Identity == nil
	assets, err := Assets("../../internal/webui/assets")
	if err != nil {
		t.Fatal(err)
	}
	rpc := testManagerRPC(t, g, attachmenthttp.Handler{Uploader: f})
	var h http.Handler
	if c.Identity == nil {
		served, stop, err := Handler(c, conn, assets, rpc)
		if err != nil {
			t.Fatal(err)
		}
		defer stop()
		h = served
	} else {
		mirrorInterval = 500 * time.Millisecond
		updateIdle, updateActive, updateSweep = time.Second, 200*time.Millisecond, time.Second
		hub := &fixtureHub{start: func() (http.Handler, func()) {
			identity := *c.Identity
			identity.StateDir = t.TempDir()
			fixtureSuspended(t, identity.StateDir)
			c := c
			c.Identity = &identity
			served, stop, err := Handler(c, conn, assets, rpc)
			if err != nil {
				t.Error(err)
				return http.NotFoundHandler(), func() {}
			}
			return fixtureNodes(t, c.Origin, served), stop
		}}
		hub.reset()
		defer func() { hub.stop() }()
		h = hub
	}
	s := httptest.NewUnstartedServer(h)
	s.Listener.Close()
	s.Listener, err = net.Listen("tcp", c.Listen)
	if err != nil {
		t.Fatal(err)
	}
	if c.plaintext() {
		s.Start()
	} else {
		// As the gateway serves TLS. Over HTTP/1.1 a page's streams take five of the
		// six connections a browser makes, and one sound being loaded the last.
		s.EnableHTTP2 = true
		s.StartTLS()
	}
	defer s.Close()
	t.Log("web fixture ready")
	time.Sleep(10 * time.Minute)
}

// fixtureHost is the host helper that `cxz web config-editor` runs, over a
// directory of the test's own.
func fixtureHost(t *testing.T, editor configeditor.Editor) http.Handler {
	root := t.TempDir()
	return hostadmin.Topics{
		"share": hostadmin.Share{Root: root, Publish: func(context.Context, filemap.Bundle) error { return nil }},
		"engine": hostadmin.Engine{
			Root:    root,
			Publish: func(context.Context, string) error { return nil },
			Running: func(context.Context) (bool, error) { return true, nil },
		},
		configeditor.Topic: editor.Host(),
	}
}

// fixtureEditor has the devcontainer files of an installation.
func fixtureEditor(t *testing.T) configeditor.Editor {
	return configeditor.Editor{
		Root:    t.TempDir(),
		Publish: func(context.Context, projectconfig.Spec) error { return nil },
		Access: func(ctx context.Context, spec projectconfig.Spec) ([]string, error) {
			return workspace.SharedAccess(ctx, spec, strings.Repeat("o", 24))
		},
	}
}

// fixtureSuspended leaves somebody in the hub's store who came by a provider the
// fixture does not have, and the node of theirs that joined.
func fixtureSuspended(t *testing.T, dir string) {
	s, err := hubstore.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	user, err := s.SignIn(t.Context(), hubstore.SignIn{ID: uuid.UUID(hubtest.ID("carol")), Email: "carol@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	_, token, _, err := s.CreateNode(t.Context(), user.ID, "carols")
	if err == nil {
		_, _, err = s.Redeem(t.Context(), token)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// fixtureHub is a hub that starts over when asked to, so that no test finds
// what another one left, or failed to take away. Who was signed in is not
// anymore.
type fixtureHub struct {
	start func() (http.Handler, func())

	mu     sync.RWMutex
	served http.Handler
	stop   func()
}

func (h *fixtureHub) reset() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stop != nil {
		h.stop()
	}
	h.served, h.stop = h.start()
}

func (h *fixtureHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost && r.URL.Path == "/fixture/reset" {
		h.reset()
		return
	}
	h.mu.RLock()
	served := h.served
	h.mu.RUnlock()
	served.ServeHTTP(w, r)
}

// fixtureNodes adds the machines a browser cannot be: a gateway attached with a
// credential, and what is done to skills and accounts on it.
func fixtureNodes(t *testing.T, origin string, hub http.Handler) http.Handler {
	at, err := url.Parse(origin)
	if err != nil {
		t.Fatal(err)
	}
	library := newNodeSkills(t)
	registered := newNodeAccounts(t)
	g := grpc.NewServer()
	resource.RegisterSkillServiceServer(g, fixtureSkills{library})
	resource.RegisterSkillActivationServiceServer(g, fixtureActivations{nodeSkills: library})
	resource.RegisterProjectServiceServer(g, &fixtureProjects{})
	resource.RegisterAccountServiceServer(g, registered)
	resource.RegisterSessionServiceServer(g, &browserFixture{assetRoot: t.TempDir()})
	resource.RegisterNotificationServiceServer(g, fixtureNotifications{})
	resource.RegisterInstallationServiceServer(g, newFixtureInstallation(t))
	rpc := testManagerRPC(t, g)
	manager := newUpdater(origin)
	manager.set(func(s *hubupdate.Status) { s.Mode = "self" })
	own := managerConn(t, manager)
	mux := http.NewServeMux()
	mux.Handle("/", hub)
	mux.HandleFunc("POST /fixture/attach", func(_ http.ResponseWriter, r *http.Request) {
		attachManaged(t, at, "node", r.FormValue("credential"), own, rpc, func(c *Config) {
			c.Host, c.HostChanges = fixtureHost(t, fixtureEditor(t)), true
		})
	})
	// What the host of the attached machine is set to, and what becomes of the
	// update it was asked for.
	mux.HandleFunc("POST /fixture/update-mode", func(_ http.ResponseWriter, r *http.Request) {
		manager.set(func(s *hubupdate.Status) { s.Mode = r.FormValue("mode") })
	})
	mux.HandleFunc("POST /fixture/update", func(_ http.ResponseWriter, r *http.Request) {
		manager.becomes(t, func(p *hubupdate.Progress) {
			p.State, p.Reason = r.FormValue("state"), r.FormValue("reason")
			p.Turns, _ = strconv.Atoi(r.FormValue("turns"))
		})
	})
	mux.HandleFunc("POST /fixture/edit", func(_ http.ResponseWriter, r *http.Request) {
		library.edit(t, r.FormValue("name"), r.FormValue("text"))
	})
	mux.HandleFunc("POST /fixture/register", func(_ http.ResponseWriter, r *http.Request) {
		registered.register(t, r.FormValue("agent"), r.FormValue("alias"), r.FormValue("name"))
	})
	mux.HandleFunc("POST /fixture/rename", func(_ http.ResponseWriter, r *http.Request) {
		registered.edit(t, r.FormValue("alias"), resource.AccountPatchRequest_builder{Name: proto.String(r.FormValue("name"))})
	})
	mux.HandleFunc("GET /fixture/accounts", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(registered.has(t))
	})
	mux.HandleFunc("GET /fixture/skills", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(library.has(t))
	})
	return mux
}

var fixtureProject = resource.Project_builder{Id: projectid.Bytes("project"), Alias: "demo", Name: "Demo project", Status: resource.ProjectStatus_builder{ContainerState: resource.ContainerState_CONTAINER_STATE_RUNNING, RemoteWorkspace: "/workspace"}.Build()}.Build()

type fixtureAccounts struct {
	resource.UnimplementedAccountServiceServer
}

type fixtureInstallation struct {
	resource.UnimplementedInstallationServiceServer
	// policies is where the record limits are kept; see browser_records_test.go.
	policies string
	// models is where the default models are kept.
	models string
	docker *fixtureEngine
}

func newFixtureInstallation(t *testing.T) fixtureInstallation {
	return fixtureInstallation{policies: t.TempDir(), models: t.TempDir(), docker: &fixtureEngine{state: "running", cache: "2GB"}}
}

// fixtureEngine is what the engine controls change.
type fixtureEngine struct {
	mu           sync.Mutex
	state, cache string
}

func (fixtureInstallation) Version(context.Context, *resource.EngineRequest) (*resource.InstallationVersion, error) {
	return resource.InstallationVersion_builder{
		Version: proto.String("v9.8.7"), Revision: proto.String(strings.Repeat("abcd", 10)),
		Pin: proto.String("v9.8.7"), ProjectBackend: proto.String("docker"),
	}.Build(), nil
}

func (f fixtureInstallation) ModelDefaults(context.Context, *resource.ModelDefaultsRequest) (*resource.InstallationModelDefaults, error) {
	return fixtureModelDefaults(modeldefault.Load(f.models))
}

func (f fixtureInstallation) SaveModelDefault(_ context.Context, r *resource.SaveModelDefaultRequest) (*resource.InstallationModelDefaults, error) {
	return fixtureModelDefaults(modeldefault.Set(f.models, r.GetAgent(), r.GetModel()))
}

func fixtureModelDefaults(d modeldefault.Defaults, err error) (*resource.InstallationModelDefaults, error) {
	if err != nil {
		return nil, err
	}
	out := resource.InstallationModelDefaults_builder{}
	for _, v := range d.Reply().Items {
		out.Items = append(out.Items, resource.ModelDefault_builder{Agent: &v.Agent, Model: &v.Model}.Build())
	}
	return out.Build(), nil
}

func (f fixtureInstallation) Engine(context.Context, *resource.EngineRequest) (*resource.EngineInfo, error) {
	f.docker.mu.Lock()
	defer f.docker.mu.Unlock()
	info := resource.EngineInfo_builder{
		Mode: resource.EngineMode_ENGINE_MODE_DIND.Enum(), State: proto.String(f.docker.state),
		Image: proto.String("docker:dind"), ConfiguredImage: proto.String("docker:dind"),
	}.Build()
	if f.docker.state == "running" {
		info.SetHealth("healthy")
		info.SetBuildCache(f.docker.cache)
		info.SetReclaimable(f.docker.cache)
	}
	return info, nil
}

func (f fixtureInstallation) StartEngine(_ context.Context, r *resource.StartEngineRequest) (*resource.EngineReply, error) {
	if r.HasSpec() {
		return nil, status.Error(codes.InvalidArgument, "the web must start the saved settings")
	}
	return f.engine("running", "2GB", "tcp://engine")
}

func (f fixtureInstallation) StopEngine(context.Context, *resource.EngineRequest) (*resource.EngineReply, error) {
	return f.engine("not running", "2GB", "Docker engine removed; cache volume retained")
}

func (f fixtureInstallation) PruneEngine(context.Context, *resource.EngineRequest) (*resource.EngineReply, error) {
	return f.engine("running", "0B", "ID\tSIZE\nTotal:\t2GB")
}

func (f fixtureInstallation) engine(state, cache, reply string) (*resource.EngineReply, error) {
	f.docker.mu.Lock()
	defer f.docker.mu.Unlock()
	f.docker.state, f.docker.cache = state, cache
	return resource.EngineReply_builder{Status: &reply}.Build(), nil
}

func (fixtureInstallation) Agents(context.Context, *resource.AgentsRequest) (*resource.AgentProfiles, error) {
	return &resource.AgentProfiles{}, nil
}

func (fixtureAccounts) List(context.Context, *resource.AccountListRequest) (*resource.AccountListResponse, error) {
	return &resource.AccountListResponse{}, nil
}

// RenderDevcontainer answers as the manager does for a Compose devcontainer.
func (fixtureInstallation) RenderDevcontainer(_ context.Context, r *resource.RenderDevcontainerRequest) (*resource.RenderDevcontainerReply, error) {
	if r.GetHandle() != projectid.String(fixtureProject.GetId()) {
		return nil, status.Error(codes.NotFound, "project not found: "+r.GetHandle())
	}
	file := func(name, source, role, data string) *resource.RenderedFile {
		return resource.RenderedFile_builder{Name: &name, Source: &source, Role: &role, Data: []byte(data)}.Build()
	}
	stands := resource.RenderDevcontainerReply_builder{DefaultTemplate: proto.Bool(true), Outdated: proto.Bool(true)}
	if r.GetBrief() {
		return stands.Build(), nil
	}
	return resource.RenderDevcontainerReply_builder{DefaultTemplate: stands.DefaultTemplate, Outdated: stands.Outdated, Files: []*resource.RenderedFile{
		file("devcontainer.json", "/state/projects/project/devcontainer.json", "what cxz passed to the devcontainer CLI", "{\"service\": \"dev\"}\n"),
		file("compose/01-docker-compose.yaml", "/state/projects/project/templates/0/docker-compose.yaml", "a Compose file from the project's devcontainer", "services:\n  dev:\n    image: fixture\n"),
		file("compose/resolved.yaml", "docker compose config", "the merge of the files above", "services:\n  dev:\n    image: fixture-merged\n"),
	}}.Build(), nil
}

type fixtureProjects struct {
	resource.UnimplementedProjectServiceServer
	probe string
	mu    sync.Mutex
	// What Start and Remove changed about fixtureProject.
	changed *resource.Project
}

func (p *fixtureProjects) current() *resource.Project {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.changed == nil {
		return fixtureProject
	}
	return p.changed
}

func (p *fixtureProjects) change(edit func(*resource.Project)) *resource.Project {
	next := proto.Clone(p.current()).(*resource.Project)
	edit(next)
	next.SetDateUpdated(timestamppb.Now())
	p.mu.Lock()
	defer p.mu.Unlock()
	p.changed = next
	return next
}

func (p *fixtureProjects) Remove(context.Context, *resource.ProjectControl) (*resource.Project, error) {
	return p.change(func(v *resource.Project) {
		v.GetStatus().SetContainerState(resource.ContainerState_CONTAINER_STATE_ABSENT)
	}), nil
}

// refuse is what the manager does before a container is made or started: a
// configuration outside the workspace, and one that asks for something dangerous
// until it is trusted.
func (*fixtureProjects) refuse(r *resource.ProjectStartRequest) error {
	if strings.HasPrefix(r.GetConfig(), "../") {
		return status.Errorf(codes.InvalidArgument, "%q is outside the project's workspace /host/workspace", filepath.Join("/host/workspace", r.GetConfig()))
	}
	if strings.Contains(r.GetConfig(), "privileged") && !r.GetTrustConfig() {
		label := fmt.Sprintf("configuration %q:", filepath.Join("/host/workspace", r.GetConfig()))
		return &configtrust.Required{
			Findings: []string{label + `  - "/privileged": privileged container requested`, label + `  - "/mounts/0": bind mount of "/etc", outside the workspace`},
			Classes:  []configtrust.Class{configtrust.Privilege, configtrust.Path},
		}
	}
	return nil
}

func (p *fixtureProjects) Check(_ context.Context, r *resource.ProjectStartRequest) (*resource.ProjectCheckReply, error) {
	return &resource.ProjectCheckReply{}, p.refuse(r)
}

// Start also refuses a changed configuration while there is a container.
func (p *fixtureProjects) Start(_ context.Context, r *resource.ProjectStartRequest) (*resource.Project, error) {
	if err := p.refuse(r); err != nil {
		return nil, err
	}
	current := p.current()
	if r.GetConfig() != "" && r.GetConfig() != current.GetConfig() && current.GetStatus().GetContainerState() != resource.ContainerState_CONTAINER_STATE_ABSENT {
		return nil, status.Error(codes.FailedPrecondition, "configuration changed since this container was created; recreate the project to apply it")
	}
	return p.change(func(v *resource.Project) {
		if r.GetConfig() != "" {
			v.SetConfig(r.GetConfig())
		}
		v.GetStatus().SetContainerState(resource.ContainerState_CONTAINER_STATE_RUNNING)
	}), nil
}

func (*fixtureProjects) Paths(r *resource.ProjectPathsRequest, s grpc.ServerStreamingServer[resource.ProjectPathsReply]) error {
	entry := func(name string, directory bool) *resource.ProjectPathEntry {
		return resource.ProjectPathEntry_builder{Name: &name, Directory: &directory}.Build()
	}
	entries := []*resource.ProjectPathEntry{entry("README.md", false)}
	switch r.GetPath() {
	case "/workspace/":
		entries = append(entries, entry(".devcontainer", true))
	case "/workspace/.devcontainer/":
		entries = []*resource.ProjectPathEntry{entry("devcontainer.json", false), entry("privileged", true)}
	case "/workspace/.devcontainer/privileged/":
		entries = []*resource.ProjectPathEntry{entry("devcontainer.json", false)}
	}
	return s.Send(resource.ProjectPathsReply_builder{Entries: entries}.Build())
}
func (*fixtureProjects) Download(r *resource.ProjectDownloadRequest, s grpc.ServerStreamingServer[resource.ProjectDownloadReply]) error {
	data := []byte("# Fixture workspace\n\nA readonly file preview.\n")
	switch r.GetPath() {
	case "/tmp/report.md", "/tmp/a report.md":
		data = []byte("# Linked report\n\nRead from " + r.GetPath() + "\n")
	case "/tmp/missing.md":
		return status.Error(codes.NotFound, "report does not exist")
	}
	size := int64(len(data))
	return s.Send(resource.ProjectDownloadReply_builder{Data: data, TotalSize: &size}.Build())
}

// Opt-in real IDE probe: this test-owned container already has the helper and
// pinned release installed. Ordinary browser tests still need no Docker.
func (p *fixtureProjects) Editor(ctx context.Context, _ *resource.ProjectEditorRequest) (*resource.ProjectEditorReply, error) {
	if p.probe == "" {
		return nil, fmt.Errorf("real editor probe is opt-in")
	}
	data, err := dockerx.Run(ctx, "exec", p.probe, "/tmp/cxz", "_editor-start", "project", "/workspace")
	if err != nil {
		return nil, err
	}
	var result editor.Result
	if err = json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	return resource.ProjectEditorReply_builder{Workspace: &result.Workspace, ConnectionToken: &result.Token}.Build(), nil
}
func (p *fixtureProjects) EditorTunnel(stream grpc.BidiStreamingServer[resource.ProjectEditorTunnelRequest, resource.ProjectEditorTunnelReply]) error {
	if p.probe == "" {
		return fmt.Errorf("real editor probe is opt-in")
	}
	if _, err := stream.Recv(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(stream.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", "exec", "-i", p.probe, "/tmp/cxz", "_editor-tunnel")
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer out.Close()
	if err = cmd.Start(); err != nil {
		return err
	}
	defer func() { cancel(); cmd.Wait() }()
	if err = stream.Send(resource.ProjectEditorTunnelReply_builder{Ready: boolPointer(true)}.Build()); err != nil {
		return err
	}
	go func() {
		for {
			r, err := stream.Recv()
			if err != nil {
				return
			}
			if _, err = in.Write(r.GetInput()); err != nil {
				return
			}
		}
	}()
	buf := make([]byte, 65536)
	for {
		n, err := out.Read(buf)
		if n > 0 {
			if e := stream.Send(resource.ProjectEditorTunnelReply_builder{Output: append([]byte(nil), buf[:n]...)}.Build()); e != nil {
				return e
			}
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

func (p *fixtureProjects) List(context.Context, *resource.ProjectListRequest) (*resource.ProjectListResponse, error) {
	return resource.ProjectListResponse_builder{Items: []*resource.Project{p.current()}}.Build(), nil
}
func (p *fixtureProjects) Get(context.Context, *resource.ProjectGetRequest) (*resource.Project, error) {
	return p.current(), nil
}
func (p *fixtureProjects) Watch(_ *resource.ProjectWatchRequest, s grpc.ServerStreamingServer[resource.ProjectWatchResponse]) error {
	project := p.current()
	if err := s.Send(resource.ProjectWatchResponse_builder{SnapshotComplete: proto.Bool(true), Items: []*resource.ProjectWatchItem{resource.ProjectWatchItem_builder{Id: project.GetId(), Value: project}.Build()}}.Build()); err != nil {
		return err
	}
	<-s.Context().Done()
	return s.Context().Err()
}

type fixtureNotifications struct {
	resource.UnimplementedNotificationServiceServer
}

func (fixtureNotifications) Read(context.Context, *resource.NotificationReadRequest) (*resource.NotificationReadResponse, error) {
	return resource.NotificationReadResponse_builder{ReaderId: resourceid.Bytes(16, "operator")}.Build(), nil
}
func (fixtureNotifications) Listen(_ *resource.NotificationListenRequest, stream grpc.ServerStreamingServer[resource.NotificationListenResponse]) error {
	if err := stream.Send(resource.NotificationListenResponse_builder{Ready: resource.NotificationListenReady_builder{ReaderId: resourceid.Bytes(16, "operator")}.Build()}.Build()); err != nil {
		return err
	}
	<-stream.Context().Done()
	return stream.Context().Err()
}
func (f *browserFixture) ReadState(context.Context, *resource.SessionReadStateRequest) (*resource.SessionReadState, error) {
	return resource.SessionReadState_builder{ReaderId: resourceid.Bytes(16, "operator"), Generation: "fixture"}.Build(), nil
}
func (f *browserFixture) MarkRead(_ context.Context, r *resource.SessionMarkReadRequest) (*resource.SessionReadState, error) {
	return resource.SessionReadState_builder{ReaderId: resourceid.Bytes(16, "operator"), Generation: "fixture", ThroughSeq: r.GetThroughSeq()}.Build(), nil
}

type browserFixture struct {
	resource.UnimplementedSessionServiceServer
	mu           sync.Mutex
	events       []*resource.SessionEvent
	resolved     bool
	transcriptDB *sql.DB
	assetRoot    string
	mcp          *fixtureMcp
}

func (f *browserFixture) UploadAttachment(ctx context.Context, in assets.Upload, src io.Reader) (string, error) {
	if in.SessionID != "session" {
		return "", status.Error(codes.NotFound, "session unavailable")
	}
	if in.RunID != "run" {
		return "", status.Error(codes.FailedPrecondition, "session run changed")
	}
	path, err := assets.Add(ctx, f.assetRoot, "project", in.SessionID, in.Name, in.Size, src)
	if err != nil {
		return "", err
	}
	if in.Name == "report.bin" {
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(data, []byte{0, 255, 13, 10}) {
			return "", status.Error(codes.InvalidArgument, "binary fixture changed")
		}
	}
	rel, err := filepath.Rel(assets.ExportRoot(f.assetRoot, "project"), path)
	return filepath.ToSlash(filepath.Join(assets.MountPath, rel)), err
}

func (f *browserFixture) snapshot() *resource.Session {
	pending := []*resource.SessionEvent{}
	if !f.resolved {
		pending = append(pending, resource.SessionEvent_builder{Seq: 3, RunId: "run", Kind: "approval", Text: "AskUserQuestion", RequestId: "q", Payload: []byte(`{"input":{"questions":[{"question":"Which environment?","options":[{"label":"Development","description":"Use a disposable environment"},{"label":"Production"}]}]}}`)}.Build())
	}
	return resource.Session_builder{Id: resourceid.Bytes(8, "session"), RuntimeId: "session", Alias: "demo-chat", Name: "Demo conversation", Agent: "claude", Project: fixtureProject, Status: resource.SessionStatus_builder{RunId: "run", State: "idle", LastSeq: 3, PermissionMode: "full", Pending: pending}.Build()}.Build()
}
func (f *browserFixture) Get(context.Context, *resource.SessionGetRequest) (*resource.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snapshot(), nil
}
func (f *browserFixture) List(context.Context, *resource.SessionListRequest) (*resource.SessionListResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return resource.SessionListResponse_builder{Items: []*resource.Session{f.snapshot()}}.Build(), nil
}
func (f *browserFixture) Watch(_ *resource.SessionWatchRequest, s grpc.ServerStreamingServer[resource.SessionWatchResponse]) error {
	f.mu.Lock()
	value := f.snapshot()
	f.mu.Unlock()
	if err := s.Send(resource.SessionWatchResponse_builder{SnapshotComplete: proto.Bool(true), Items: []*resource.SessionWatchItem{resource.SessionWatchItem_builder{Id: value.GetId(), Value: value}.Build()}}.Build()); err != nil {
		return err
	}
	<-s.Context().Done()
	return s.Context().Err()
}

// The production client requests background snapshots alongside conversation events.
func (*browserFixture) Background(context.Context, *resource.SessionBackgroundRequest) (*resource.SessionBackgroundReply, error) {
	return resource.SessionBackgroundReply_builder{Data: []byte(`{}`)}.Build(), nil
}

func (f *browserFixture) History(_ context.Context, r *resource.SessionEventsRequest) (*resource.SessionEventBatch, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.events == nil {
		f.events = []*resource.SessionEvent{resource.SessionEvent_builder{Seq: 1, RunId: "run", Kind: "input", Text: "Show the project"}.Build(), resource.SessionEvent_builder{Seq: 2, RunId: "run", Kind: "assistant", Text: "## Ready\n\nHello **mobile**. <span style=\"position:fixed;inset:0;color:red\">style fixture</span>\n\n```go\nfmt.Println(\"안녕\")\n```\n\n[report **file**](/tmp/report.md) · [encoded report](/tmp/a%20report.md#section) · [missing report](/tmp/missing.md) · [External](https://example.com/) · [Network](//example.com/docs)\n\n<script>window.pwned=true</script>", Response: resource.ResponseMetadata_builder{Model: "fixture-model", Effort: "high", ModelSource: "response", EffortSource: "settings"}.Build()}.Build()}
		f.events[1].SetTimeMs(time.Now().UnixMilli())
		f.events = append(f.events, resource.SessionEvent_builder{Seq: 4, RunId: "run", Kind: "turn_end", Text: "completed", Response: resource.ResponseMetadata_builder{CompletionJson: []byte(`{"response_seq":"2","duration_ms":4200,"duration_source":"provider","token_scope":"turn","metrics":{"input_tokens":1200,"output_tokens":320}}`)}.Build()}.Build())
	}
	var out []*resource.SessionEvent
	for _, e := range f.events {
		if e.GetSeq() > r.GetAfterSeq() {
			out = append(out, e)
		}
	}
	return resource.SessionEventBatch_builder{Events: out}.Build(), nil
}
func (f *browserFixture) Events(r *resource.SessionEventsRequest, s grpc.ServerStreamingServer[resource.SessionEvent]) error {
	cursor := r.GetAfterSeq()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-s.Context().Done():
			return s.Context().Err()
		case <-ticker.C:
			f.mu.Lock()
			pending := append([]*resource.SessionEvent(nil), f.events...)
			f.mu.Unlock()
			for _, e := range pending {
				if e.GetSeq() > cursor {
					if err := s.Send(e); err != nil {
						return err
					}
					cursor = e.GetSeq()
				}
			}
		}
	}
}
func (f *browserFixture) Send(_ context.Context, r *resource.SessionSendRequest) (*resource.SessionReceipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, resource.SessionEvent_builder{Seq: uint64(10 + len(f.events)), RunId: r.GetRunId(), Kind: "input", Text: r.GetText()}.Build())
	return resource.SessionReceipt_builder{ClientId: proto.String(r.GetClientId()), Status: proto.String("accepted")}.Build(), nil
}
func (f *browserFixture) Reply(_ context.Context, r *resource.SessionReplyRequest) (*resource.SessionReceipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resolved = true
	f.events = append(f.events, resource.SessionEvent_builder{Seq: uint64(10 + len(f.events)), RunId: r.GetRunId(), Kind: "approval_resolved", RequestId: r.GetRequestId(), Text: "allowed"}.Build())
	return resource.SessionReceipt_builder{ClientId: proto.String(r.GetClientId()), Status: proto.String("accepted")}.Build(), nil
}

// Permission answers as the supervisor does: the policy is one journal event,
// and the session's saved status does not follow it.
func (f *browserFixture) Permission(_ context.Context, r *resource.SessionPermissionRequest) (*resource.SessionReceipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.GetMode() != "ask" && r.GetMode() != "full" {
		return nil, status.Error(codes.InvalidArgument, "permission mode must be ask or full")
	}
	f.events = append(f.events, resource.SessionEvent_builder{Seq: uint64(10 + len(f.events)), RunId: r.GetRunId(), Kind: "permission", Text: r.GetMode()}.Build())
	return resource.SessionReceipt_builder{ClientId: proto.String(r.GetClientId()), Status: proto.String("accepted")}.Build(), nil
}
