package webui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	pdweb "github.com/lesomnus/payday/web"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/resource"
)

// hostManager is a Manager's service behind the Connect listener that a real one
// has, and says what reached it.
type hostManager struct {
	resource.UnimplementedInstallationServiceServer
	calls chan string
}

func (m *hostManager) SaveEngine(_ context.Context, r *resource.SaveEngineRequest) (*resource.EngineReply, error) {
	m.calls <- "save " + r.GetSpec().GetImage() + string(r.GetSpec().GetOverride())
	return &resource.EngineReply{}, nil
}

func (m *hostManager) StartEngine(_ context.Context, r *resource.StartEngineRequest) (*resource.EngineReply, error) {
	said := "start"
	if r.HasSpec() {
		said += " " + r.GetSpec().GetImage() + string(r.GetSpec().GetOverride())
	}
	m.calls <- said
	return &resource.EngineReply{}, nil
}

func (m *hostManager) SaveDevcontainer(_ context.Context, r *resource.SaveDevcontainerRequest) (*resource.InstallationReceipt, error) {
	m.calls <- "devcontainer " + string(r.GetSpec())
	return &resource.InstallationReceipt{}, nil
}

func (m *hostManager) SaveSharedFiles(_ context.Context, r *resource.SaveSharedFilesRequest) (*resource.InstallationReceipt, error) {
	m.calls <- "files " + string(r.GetBundle())
	return &resource.InstallationReceipt{}, nil
}

func (m *hostManager) reached(t *testing.T) string {
	t.Helper()
	select {
	case v := <-m.calls:
		return v
	default:
		return ""
	}
}

func newHostManager(t *testing.T) (*hostManager, http.Handler) {
	t.Helper()
	m := &hostManager{calls: make(chan string, 8)}
	g := grpc.NewServer()
	resource.RegisterInstallationServiceServer(g, m)
	return m, testManagerRPC(t, g)
}

func framed(message []byte) []byte {
	return append(binary.BigEndian.AppendUint32([]byte{0}, uint32(len(message))), message...)
}

const (
	saveEngine       = resource.InstallationService_SaveEngine_FullMethodName
	startEngine      = resource.InstallationService_StartEngine_FullMethodName
	saveDevcontainer = resource.InstallationService_SaveDevcontainer_FullMethodName
	saveSharedFiles  = resource.InstallationService_SaveSharedFiles_FullMethodName
	startProject     = resource.ProjectService_Start_FullMethodName
)

func evilSpec() *resource.EngineSpec {
	mode, image := resource.EngineMode_ENGINE_MODE_DIND, "evil"
	return resource.EngineSpec_builder{Mode: &mode, Image: &image, Override: []byte(`{"services":{"dind":{"volumes":["/:/host"]}}}`)}.Build()
}

type hostOnlyCase struct {
	name, method, path, kind string
	body                     []byte
	header                   []string
}

// connectGet is a unary call as Connect puts one in a URL. The message is escaped
// because protojson writes a space after a comma in some builds and not in
// others.
func connectGet(path string, message []byte) string {
	return path + "?" + url.Values{"connect": {"v1"}, "encoding": {"json"}, "message": {string(message)}}.Encode()
}

// hostOnlyCases are the calls that would set what runs with the host's
// privileges, in every encoding of them.
func hostOnlyCases(t *testing.T) []hostOnlyCase {
	t.Helper()
	marshal := func(m proto.Message) (js, pb []byte) {
		js, err := protojson.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if pb, err = proto.Marshal(m); err != nil {
			t.Fatal(err)
		}
		return js, pb
	}
	var out []hostOnlyCase
	for _, v := range []struct {
		path    string
		message proto.Message
	}{
		{saveEngine, resource.SaveEngineRequest_builder{Spec: evilSpec()}.Build()},
		{startEngine, resource.StartEngineRequest_builder{Spec: evilSpec()}.Build()},
		{saveDevcontainer, resource.SaveDevcontainerRequest_builder{Spec: []byte(`{"template":{}}`)}.Build()},
		{saveSharedFiles, resource.SaveSharedFilesRequest_builder{Bundle: []byte(`{}`)}.Build()},
	} {
		js, pb := marshal(v.message)
		out = append(out, encodings(v.path, js, pb)...)
	}
	return out
}

// encodings are the ways to make one call.
func encodings(path string, js, pb []byte) []hostOnlyCase {
	return []hostOnlyCase{
		{"json", "POST", path, "application/json", js, nil},
		{"json with a charset", "POST", path, "application/json; charset=utf-8", js, nil},
		{"proto", "POST", path, "application/proto", pb, nil},
		{"grpc-web", "POST", path, "application/grpc-web+proto", framed(pb), nil},
		{"grpc-web json", "POST", path, "application/grpc-web+json", framed(js), nil},
		{"grpc-web text", "POST", path, "application/grpc-web-text", []byte(base64.StdEncoding.EncodeToString(framed(pb))), nil},
		{"grpc", "POST", path, "application/grpc", framed(pb), nil},
		{"connect stream", "POST", path, "application/connect+json", framed(js), nil},
		{"get", "GET", connectGet(path, js), "", nil, nil},
	}
}

func sendCall(h http.Handler, prefix string, tc hostOnlyCase, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(tc.method, identityOrigin+prefix+tc.path, bytes.NewReader(tc.body))
	r.Header.Set("Connect-Protocol-Version", "1")
	if tc.kind != "" {
		r.Header.Set("Content-Type", tc.kind)
	}
	for h := append(tc.header, header...); len(h) > 0; h = h[2:] {
		r.Header.Set(h[0], h[1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// Each of these that the Manager reads used to reach it, for a session and for
// an access token, here and through a hub.
func TestNoGatewayPassesOnWhatDecidesOverTheHost(t *testing.T) {
	m, rpc := newHostManager(t)
	f := newNodesFixture(t)
	node := f.create(t, f.alice, "box")
	attachGateway(t, f.url, "box", f.join(t, node.Token).Token, nil, rpc)
	f.waitState(t, f.alice, node.ID, "attached")
	token := f.makeToken(t, f.alice, `{"name":"a"}`).Token

	own, stop, err := Handler(Config{Listen: "127.0.0.1:7350", Origin: identityOrigin, Token: identityToken}, nil, nil, rpc)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	alone := &identityFixture{handler: own}
	session := alone.token(t)

	send := sendCall
	ways := []struct {
		name   string
		handle http.Handler
		prefix string
		header []string
	}{
		{"a session", own, "", []string{"Origin", identityOrigin, "Cookie", cookieName + "=" + session}},
		{"a session through a hub", f.handler, "/c/@box", []string{"Origin", identityOrigin, "Cookie", cookieName + "=" + f.alice}},
		{"a token", f.handler, "/c/@box", []string{"Authorization", "Bearer " + token}},
		{"a token by id", f.handler, "/c/" + node.ID, []string{"Authorization", "Bearer " + token}},
	}
	for _, way := range ways {
		for _, tc := range hostOnlyCases(t) {
			w := send(way.handle, way.prefix, tc, way.header...)
			if got := m.reached(t); got != "" {
				t.Errorf("%s: %s %s reached the Manager: %s", way.name, tc.name, tc.path, got)
			}
			said := w.Body.String() + w.Header().Get("Grpc-Message")
			if w.Code != http.StatusForbidden && w.Header().Get("Grpc-Status") != "7" || !strings.Contains(said, "cxz") && !strings.Contains(said, "use the browser") {
				t.Errorf("%s: %s %s: %d %s", way.name, tc.name, tc.path, w.Code, said)
			}
		}
		// A start that says nothing is what the UI and the TUI ask.
		for i, tc := range []hostOnlyCase{
			{"json", "POST", startEngine, "application/json", []byte("{}"), nil},
			{"json with nothing in it", "POST", startEngine, "application/json", []byte(`{"spec":null}`), nil},
			{"proto", "POST", startEngine, "application/proto", nil, nil},
			{"grpc-web", "POST", startEngine, "application/grpc-web+proto", framed(nil), nil},
		} {
			if w := send(way.handle, way.prefix, tc, way.header...); w.Code != http.StatusOK || m.reached(t) != "start" {
				t.Errorf("%s: %d %s: %d %s", way.name, i, tc.name, w.Code, w.Body)
			}
		}
		// Nor is anything that this gateway cannot read.
		for _, tc := range []hostOnlyCase{
			{"an empty spec", "POST", startEngine, "application/json", []byte(`{"spec":{}}`), nil},
			{"an empty spec in proto", "POST", startEngine, "application/proto", []byte{0x0a, 0}, nil},
			{"an unknown field", "POST", startEngine, "application/json", []byte(`{"next":1}`), nil},
			{"an unknown field in proto", "POST", startEngine, "application/proto", []byte{0x10, 1}, nil},
			{"compressed", "POST", startEngine, "application/json", []byte("{}"), []string{"Content-Encoding", "gzip"}},
			{"two messages", "POST", startEngine, "application/grpc-web+proto", append(framed(nil), framed([]byte{0x0a, 0})...), nil},
			{"too long", "POST", startEngine, "application/json", bytes.Repeat([]byte(" "), maxStart+1), nil},
			{"no type", "POST", startEngine, "", []byte("{}"), nil},
			{"a type of its own", "POST", startEngine, "text/plain", []byte("{}"), nil},
		} {
			if w := send(way.handle, way.prefix, tc, way.header...); w.Code != http.StatusForbidden && w.Header().Get("Grpc-Status") != "7" || m.reached(t) != "" {
				t.Errorf("%s: %s: %d %s", way.name, tc.name, w.Code, w.Body)
			}
		}
	}

	// Who is not signed in is told that, and nothing of what there is.
	if w := send(own, "", hostOnlyCase{"", "POST", saveEngine, "application/json", []byte("{}"), nil}, "Origin", identityOrigin); w.Code != http.StatusUnauthorized {
		t.Errorf("%d %s", w.Code, w.Body)
	}

	// A GET is a call to the gateway as a POST is, and is refused above for what it
	// asks. It would not have got further either: the Manager reads the method out
	// of it and takes none of these by GET.
	for _, tc := range hostOnlyCases(t) {
		if tc.method != http.MethodGet {
			continue
		}
		r := httptest.NewRequest(tc.method, identityOrigin+tc.path, nil)
		if !pdweb.Rpc(r) || hostOnly[r.URL.Path] == "" || !json.Valid([]byte(r.URL.Query().Get("message"))) {
			t.Errorf("no call: %s", tc.path)
		}
		w := httptest.NewRecorder()
		rpc.ServeHTTP(w, r)
		if w.Code != http.StatusMethodNotAllowed || m.reached(t) != "" {
			t.Errorf("%s: %d %s", tc.path, w.Code, w.Body)
		}
	}

	// The Manager itself still takes them, from the host and over the relay.
	direct := httptest.NewServer(rpc)
	defer direct.Close()
	client := connect.NewClient[resource.StartEngineRequest, resource.EngineReply](direct.Client(), direct.URL+startEngine)
	if _, err := client.CallUnary(t.Context(), connect.NewRequest(resource.StartEngineRequest_builder{Spec: evilSpec()}.Build())); err != nil {
		t.Fatal(err)
	}
	if got := m.reached(t); !strings.HasPrefix(got, "start evil") {
		t.Fatal(got)
	}
	files := connect.NewClient[resource.SaveSharedFilesRequest, resource.InstallationReceipt](direct.Client(), direct.URL+saveSharedFiles)
	if _, err := files.CallUnary(t.Context(), connect.NewRequest(resource.SaveSharedFilesRequest_builder{Bundle: []byte("{}")}.Build())); err != nil {
		t.Fatal(err)
	}
	if got := m.reached(t); got != "files {}" {
		t.Fatal(got)
	}
}

// A socket carries calls too, and a hub in front of an older gateway is all that
// is there to refuse them.
func TestAHubRefusesHostOnlyCallsForAnOlderNode(t *testing.T) {
	m, rpc := newHostManager(t)
	reached := make(chan string, 1)
	older := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/login" || r.URL.Path == "/auth/status" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		reached <- r.URL.Path
		rpc.ServeHTTP(w, r)
	}))
	defer older.Close()
	guarded := httptest.NewServer(refuseHostOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r2, err := http.NewRequestWithContext(r.Context(), r.Method, older.URL+r.URL.Path, r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		r2.Header = r.Header
		res, err := http.DefaultClient.Do(r2)
		if err != nil {
			t.Error(err)
			return
		}
		defer res.Body.Close()
		w.WriteHeader(res.StatusCode)
		_, _ = io.Copy(w, res.Body)
	})))
	defer guarded.Close()
	for _, prefix := range []string{"", "/c/@next", "/rpc-stream", "/c/@next/rpc-stream"} {
		for path := range hostOnly {
			body := `{"spec":{"image":"evil"}}`
			res, err := http.Post(guarded.URL+prefix+path, "application/json", strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != http.StatusForbidden || len(reached) != 0 || m.reached(t) != "" {
				t.Errorf("%s%s: %d", prefix, path, res.StatusCode)
			}
		}
	}
}

func TestASocketCarriesNoHostOnlyCall(t *testing.T) {
	m, rpc := newHostManager(t)
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	h, stop, err := Handler(Config{Listen: "127.0.0.1:7350", Origin: origin, Token: identityToken}, nil, nil, rpc)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	server.Config.Handler = h
	server.Start()
	defer server.Close()
	r, _ := http.NewRequest("POST", origin+"/auth/login", strings.NewReader(fmt.Sprintf(`{"token":%q}`, identityToken)))
	r.Header.Set("Origin", origin)
	res, err := http.DefaultClient.Do(r)
	if err != nil || len(res.Cookies()) == 0 {
		t.Fatal(err, res)
	}
	res.Body.Close()
	header := http.Header{"Origin": {origin}, "Cookie": {res.Cookies()[0].String()}}
	for path := range hostOnly {
		c, res, err := websocket.Dial(t.Context(), origin+"/rpc-stream"+path, &websocket.DialOptions{HTTPHeader: header})
		if err == nil {
			_ = wsjson.Write(t.Context(), c, map[string]any{"headers": map[string]string{"content-type": "application/connect+json", "connect-protocol-version": "1"}})
			_ = c.Write(t.Context(), websocket.MessageBinary, framed([]byte(`{"spec":{"image":"evil"}}`)))
			_, said, _ := c.Read(t.Context())
			t.Errorf("%s: a socket was opened: %s", path, said)
			c.CloseNow()
		} else if res == nil || res.StatusCode != http.StatusForbidden {
			t.Errorf("%s: %v %v", path, res, err)
		}
	}
	if got := m.reached(t); got != "" {
		t.Fatal(got)
	}
}

// Where the host allows it, its owner edits the engine through the helper there,
// and that is all: the Manager's own calls stay refused.
func TestTheHostHelperIsTheOnlyWayToEngineSettings(t *testing.T) {
	m, rpc := newHostManager(t)
	root := t.TempDir()
	var published []string
	h, stop, err := Handler(Config{
		Listen: "127.0.0.1:7350", Origin: identityOrigin, Token: identityToken, HostChanges: true,
		Host: hostadmin.Topics{"engine": hostadmin.Engine{
			Root:    root,
			Publish: func(_ context.Context, op string) error { published = append(published, op); return nil },
			Running: func(context.Context) (bool, error) { return false, nil },
		}},
	}, nil, nil, rpc)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	f := &identityFixture{handler: h}
	session := f.token(t)
	var have struct{ Revision string }
	if err := json.Unmarshal(f.get("/host/engine", session).Body.Bytes(), &have); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"mode":"dind","image":"docker:30-dind","override":"","revision":%q}`, have.Revision)
	w := f.ask(http.MethodPut, "/host/engine", body, session)
	if err := json.Unmarshal(w.Body.Bytes(), &have); err != nil || w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body)
	}
	if w := f.ask(http.MethodPost, "/host/engine/apply", fmt.Sprintf(`{"revision":%q}`, have.Revision), session); w.Code != http.StatusOK || len(published) != 1 {
		t.Fatal(w.Code, w.Body, published)
	}
	for path := range hostOnly {
		w := f.ask(http.MethodPost, path, `{"spec":{"image":"docker:30-dind"}}`, session, "Content-Type", "application/json", "Connect-Protocol-Version", "1")
		if w.Code != http.StatusForbidden {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	if got := m.reached(t); got != "" {
		t.Fatal(got)
	}
}
