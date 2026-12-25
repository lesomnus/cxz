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

	"github.com/lesomnus/cxz/resource"
)

// hostOnly are the calls that decide what runs with the installation host's
// privileges, with what to run there instead. An engine spec is the image and
// the mounts of a privileged container, and the devcontainer settings are the
// mounts and the privileges of the container of every project that brings none
// of its own. Whoever sets either has the host.
//
// The Manager takes them from `cxz` on its host and from a client with a
// certificate, both of which are the host's owner. A session of a browser and an
// access token are less than that, so no gateway passes them on.
var hostOnly = map[string]string{
	resource.InstallationService_SaveEngine_FullMethodName:       "The Docker engine's settings are changed on the installation's host: run cxz edit there, then cxz docker up.",
	resource.InstallationService_StartEngine_FullMethodName:      "The Docker engine is started from here with the settings its host has saved only. To start it with others, run cxz edit on the host, then cxz docker up.",
	resource.InstallationService_SaveDevcontainer_FullMethodName: "The default devcontainer is changed on the installation's host: run cxz edit there.",
}

// maxStart is more than a request to start the engine takes that says nothing.
const maxStart = 4 << 10

// refuseHostOnly answers those calls. It is in front of what this gateway serves
// and of what it forwards, so a hub refuses them for a node whose own gateway is
// older than this.
//
// It goes by how the path ends. What precedes a method is a connection or a
// socket's prefix, of this gateway or of one behind it, and nothing else that is
// served ends in one.
func refuseHostOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, says := hostOnlyCall(r.URL.Path)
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

func hostOnlyCall(path string) (method, says string) {
	for method, says := range hostOnly {
		if strings.HasSuffix(path, method) {
			return method, says
		}
	}
	return "", ""
}

// startsAsSaved reports a request to start the engine that says nothing else,
// and leaves its body to be read again. A body that this cannot read is not one:
// the Manager might read it.
func startsAsSaved(r *http.Request) bool {
	if r.Method != http.MethodPost || r.Header.Get("Content-Encoding") != "" || r.Header.Get("Grpc-Encoding") != "" {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxStart+1))
	if err != nil || len(body) > maxStart {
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
	if !strings.HasSuffix(kind, "json") {
		// No field is set, known here or not.
		return len(body) == 0
	}
	v := &resource.StartEngineRequest{}
	return protojson.Unmarshal(body, v) == nil && proto.Size(v) == 0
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
