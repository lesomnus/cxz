package webui

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/cxz/internal/configtrust"
	"github.com/lesomnus/cxz/resource"
)

// askingProject is a project whose configuration asks for the host.
type askingProject struct {
	resource.UnimplementedProjectServiceServer
	calls chan bool
}

const askedFor = `mounts a host path outside the workspace: "/"`

func (p *askingProject) Start(_ context.Context, r *resource.ProjectStartRequest) (*resource.Project, error) {
	p.calls <- r.GetTrustConfig()
	if !r.GetTrustConfig() {
		return nil, (&configtrust.Required{Findings: []string{`configuration "/w/devcontainer.json":  - "/mounts/0": ` + askedFor}}).GRPCStatus().Err()
	}
	return &resource.Project{}, nil
}

func (p *askingProject) Check(ctx context.Context, r *resource.ProjectStartRequest) (*resource.ProjectCheckReply, error) {
	_, err := p.Start(ctx, r)
	return &resource.ProjectCheckReply{}, err
}

func (p *askingProject) reached() string {
	select {
	case v := <-p.calls:
		if v {
			return "trusted"
		}
		return "asked"
	default:
		return ""
	}
}

func startCalls(t *testing.T, r *resource.ProjectStartRequest) []hostOnlyCase {
	t.Helper()
	js, err := protojson.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	pb, err := proto.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return encodings(startProject, js, pb)
}

// Trusting a configuration is a person's to do. A program that holds a token
// used to be able to, and to have an agent write that configuration first.
func TestATokenCannotTrustAConfiguration(t *testing.T) {
	p := &askingProject{calls: make(chan bool, 8)}
	g := grpc.NewServer()
	resource.RegisterProjectServiceServer(g, p)
	f := newNodesFixture(t)
	node := f.create(t, f.alice, "box")
	attachGateway(t, f.url, "box", f.join(t, node.Token).Token, nil, testManagerRPC(t, g))
	f.waitState(t, f.alice, node.ID, "attached")
	token := []string{"Authorization", "Bearer " + f.makeToken(t, f.alice, `{"name":"a"}`).Token}
	session := []string{"Origin", identityOrigin, "Cookie", cookieName + "=" + f.alice}
	yes, no, id := true, false, "client"

	refused := append(startCalls(t, resource.ProjectStartRequest_builder{ClientId: &id, TrustConfig: &yes}.Build()),
		hostOnlyCase{"the other name", "POST", startProject, "application/json", []byte(`{"trust_config":true}`), nil},
		hostOnlyCase{"beside an unknown field", "POST", startProject, "application/json", []byte(`{"next":1,"trustConfig":true}`), nil},
		hostOnlyCase{"an unknown field", "POST", startProject, "application/proto", []byte{0xf8, 0x01, 1}, nil},
		hostOnlyCase{"twice", "POST", startProject, "application/proto", []byte{0x20, 0, 0x20, 1}, nil},
		hostOnlyCase{"compressed", "POST", startProject, "application/json", []byte(`{}`), []string{"Content-Encoding", "gzip"}},
		hostOnlyCase{"compressed grpc", "POST", startProject, "application/grpc-web+proto", framed(nil), []string{"Grpc-Encoding", "gzip"}},
		hostOnlyCase{"two messages", "POST", startProject, "application/grpc-web+proto", append(framed(nil), framed([]byte{0x20, 1})...), nil},
		hostOnlyCase{"no type", "POST", startProject, "", []byte(`{"trustConfig":true}`), nil},
	)
	for _, tc := range refused {
		tc.path = strings.Replace(tc.path, startProject, resource.ProjectService_Check_FullMethodName, 1)
		refused = append(refused, tc)
	}
	for _, prefix := range []string{"/c/@box", "/c/" + node.ID} {
		for _, tc := range refused {
			w := sendCall(f.handler, prefix, tc, token...)
			if got := p.reached(); got != "" {
				t.Errorf("%s reached the Manager: %s", tc.name, got)
			}
			said := w.Body.String() + w.Header().Get("Grpc-Message")
			if w.Code != http.StatusForbidden && w.Header().Get("Grpc-Status") != "7" || !strings.Contains(said, "browser") {
				t.Errorf("%s: %d %s", tc.name, w.Code, said)
			}
		}
	}
	// It starts projects as before, and is told what there is to trust.
	for _, r := range []*resource.ProjectStartRequest{resource.ProjectStartRequest_builder{ClientId: &id, TrustConfig: &no}.Build(), {}} {
		for _, tc := range startCalls(t, r) {
			if tc.name != "json" && tc.name != "proto" && tc.name != "json with a charset" && tc.name != "grpc-web" {
				continue
			}
			w := sendCall(f.handler, "/c/@box", tc, token...)
			if got := p.reached(); got != "asked" {
				t.Errorf("%s: %q %d %s", tc.name, got, w.Code, w.Body)
			}
		}
	}

	// A person is shown what it asks for, and may say yes to it.
	ask := hostOnlyCase{"", "POST", startProject, "application/json", []byte(`{}`), nil}
	w := sendCall(f.handler, "/c/@box", ask, session...)
	if got := p.reached(); got != "asked" || w.Code == http.StatusOK || !strings.Contains(w.Body.String(), `\"/\"`) || !strings.Contains(w.Body.String(), "outside the workspace") || !strings.Contains(w.Body.String(), "ErrorInfo") {
		t.Fatal(got, w.Code, w.Body)
	}
	check := hostOnlyCase{"", "POST", resource.ProjectService_Check_FullMethodName, "application/json", []byte(`{}`), nil}
	for name, who := range map[string][]string{"a session": session, "a token": token} {
		if w := sendCall(f.handler, "/c/@box", check, who...); p.reached() != "asked" || !strings.Contains(w.Body.String(), "outside the workspace") {
			t.Errorf("%s checks: %d %s", name, w.Code, w.Body)
		}
	}
	ask.body = []byte(`{"trustConfig":true}`)
	if w = sendCall(f.handler, "/c/@box", ask, session...); w.Code != http.StatusOK || p.reached() != "trusted" {
		t.Fatal(w.Code, w.Body)
	}
	// Nobody else is that person, the hub's administrator included.
	for name, other := range map[string]string{"administrator": f.root, "another user": f.bob} {
		w := sendCall(f.handler, "/c/"+node.ID, ask, "Origin", identityOrigin, "Cookie", cookieName+"="+other)
		if got := p.reached(); got != "" || w.Code == http.StatusOK {
			t.Errorf("%s: %q %d", name, got, w.Code)
		}
	}
}
