package webui

import (
	"context"
	"net/http"
	"regexp"

	"github.com/lesomnus/cxz/internal/connectioncatalog"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/protobuf/encoding/protojson"
)

const connectionListPath = resource.ConnectionService_List_FullMethodName

var connectionAlias = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// Connection catalog metadata is available before login so the browser can
// resolve a bookmark and show that connection's sign-in page. Answering before
// authentication is safe because a catalog row carries no credential.
func (c Config) listConnection(w http.ResponseWriter) {
	items, err := connectioncatalog.Origin{
		Alias: c.ConnectionAlias, ID: c.ConnectionID, Target: c.Origin,
	}.List(context.Background())
	if err != nil {
		http.Error(w, "invalid connection catalogue", http.StatusInternalServerError)
		return
	}
	reply := resource.ConnectionListResponse_builder{Items: items}.Build()
	data, err := protojson.Marshal(reply)
	if err != nil {
		http.Error(w, "invalid connection catalogue", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}
