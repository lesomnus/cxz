package webui

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/cxz/internal/configeditor"
	"github.com/lesomnus/cxz/resource"
)

// hostOnly are the calls that decide what runs with the installation host's
// privileges, with what to run there instead. An engine spec is the image and
// the mounts of a privileged container, and the devcontainer settings are the
// mounts and the privileges of the container of every project that brings none
// of its own. Whoever sets either has the host.
//
// The files shared with every project's agents are theirs to run: an agent's
// settings and hooks among them.
//
// The Manager takes them from `cxz` on its host and from a client with a
// certificate, both of which are the host's owner. A session of a browser and an
// access token are less than that, so no gateway passes them on.
var hostOnly = map[string]string{
	resource.InstallationService_SaveEngine_FullMethodName:       "The Docker engine's settings are changed on the installation's host: run cxz edit there, then cxz docker up.",
	resource.InstallationService_StartEngine_FullMethodName:      "The Docker engine is started from here with the settings its host has saved only. To start it with others, run cxz edit on the host, then cxz docker up.",
	resource.InstallationService_SaveDevcontainer_FullMethodName: "The default devcontainer is changed on the installation's host: run cxz edit there.",
	resource.InstallationService_SaveSharedFiles_FullMethodName:  "The files shared with agents are changed on the installation's host: run cxz config files there.",
	resource.InstallationService_HubUpdates_FullMethodName:       hubsAlone,
	resource.InstallationService_ChangeHubUpdate_FullMethodName:  hubsAlone,
}

// hubsAlone is said of what passes between a hub and the gateways attached to it.
// A browser asks the hub for it, which knows who may; see hub_updates.go.
const hubsAlone = "Updates of a node are started in the hub's settings, or on its host with cxz hub update start."

// hostFiles are the same settings as files, which a session may read where it is
// served them.
var hostFiles = map[string]string{
	configeditor.Prefix + "compose":  "The shared Compose override is changed on the installation's host: run cxz edit docker-compose there.",
	configeditor.Prefix + "template": "The default devcontainer template is changed on the installation's host, in the devcontainer directory beside its settings.jsonc.",
}

// noTrust is said to an access token that starts a project and trusts its
// configuration. Trusting is a person's answer to what they were shown; a token
// is held by a program, which can also have an agent write what it trusts.
const noTrust = "An access token cannot trust a project's configuration. Read what it asks for and trust it in the browser, or on the installation's host with cxz up."

const (
	// maxStart is more than a request to start the engine takes that says nothing.
	maxStart = 4 << 10
	// maxProjectStart is more than one to start a project does, with the settings
	// of a Kubernetes project in it.
	maxProjectStart = 1 << 20
)

// refuseHostOnly answers those calls. It is in front of what this gateway serves
// and of what it forwards, so a hub refuses them for a node whose own gateway is
// older than this.
//
// It goes by how the path ends. What precedes a method is a connection or a
// socket's prefix, of this gateway or of one behind it, and nothing else that is
// served ends in one.
func refuseHostOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isUpdatesPath(r.URL.Path) {
			// The hub's own word to a node, at whichever node or hub behind it.
			http.Error(w, hubsAlone, http.StatusForbidden)
			return
		}
		if _, token := tokenSession(r); token && raisesTrust(r.URL.Path) && !startsUntrusted(r) {
			refuseCall(w, r, noTrust)
			return
		}
		if file, says := pathEnds(r.URL.Path, hostFiles); file != "" && r.Method != http.MethodGet {
			refuseCall(w, r, says)
			return
		}
		method, says := pathEnds(r.URL.Path, hostOnly)
		if method == "" {
			next.ServeHTTP(w, r)
			return
		}
		if method == resource.InstallationService_StartEngine_FullMethodName && !strings.Contains(r.URL.Path, "/rpc-stream/") && startsAsSaved(r) {
			next.ServeHTTP(w, r)
			return
		}
		refuseCall(w, r, says)
	})
}

func pathEnds(path string, in map[string]string) (end, says string) {
	for end, says := range in {
		if strings.HasSuffix(path, end) {
			return end, says
		}
	}
	return "", ""
}

// raisesTrust reports the calls that can say yes to a configuration.
func raisesTrust(path string) bool {
	return strings.HasSuffix(path, resource.ProjectService_Start_FullMethodName) || strings.HasSuffix(path, resource.ProjectService_Check_FullMethodName)
}

// startsAsSaved reports a request to start the engine that says nothing else.
func startsAsSaved(r *http.Request) bool {
	v := &resource.StartEngineRequest{}
	// No field is set, known here or not.
	return readCall(r, maxStart, v) && proto.Size(v) == 0
}

// startsUntrusted reports a request to start a project that does not trust its
// configuration. A field that is not known here may be another way to.
func startsUntrusted(r *http.Request) bool {
	v := &resource.ProjectStartRequest{}
	return readCall(r, maxProjectStart, v) && !v.GetTrustConfig() && len(v.ProtoReflect().GetUnknown()) == 0
}

// readCall reads the one message of a call into v, and leaves the body to be
// read again. It reports false for what it cannot read: the Manager might.
func readCall(r *http.Request, limit int64, v proto.Message) bool {
	if r.Method != http.MethodPost || r.Header.Get("Content-Encoding") != "" || r.Header.Get("Grpc-Encoding") != "" {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil || int64(len(body)) > limit {
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))

	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return false
	}
	switch kind {
	case "application/json":
	case "application/proto":
	case "application/grpc", "application/grpc+proto", "application/grpc-web", "application/grpc-web+proto", "application/grpc+json", "application/grpc-web+json":
		// One message, and it is not compressed.
		if len(body) < 5 || body[0] != 0 || int(binary.BigEndian.Uint32(body[1:5])) != len(body)-5 {
			return false
		}
		body = body[5:]
	default:
		return false
	}
	if strings.HasSuffix(kind, "json") {
		return protojson.Unmarshal(body, v) == nil
	}
	return proto.Unmarshal(body, v) == nil
}

// refuseCall answers a call in its own protocol, so that a client shows what it
// says and does not take it for its session having ended.
func refuseCall(w http.ResponseWriter, r *http.Request, says string) {
	if kind := r.Header.Get("Content-Type"); strings.HasPrefix(kind, "application/grpc") {
		w.Header().Set("Content-Type", kind)
		w.Header().Set("Grpc-Status", "7")
		w.Header().Set("Grpc-Message", url.PathEscape(says))
		w.WriteHeader(http.StatusOK)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": "permission_denied", "message": says})
}
