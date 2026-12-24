package webui

import (
	"context"
	"net/http"

	"github.com/lesomnus/cxz/internal/connectioncatalog"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/protobuf/encoding/protojson"
)

const connectionListPath = resource.ConnectionService_List_FullMethodName

// catalog is what this gateway answers about connections: itself, and the ones
// it fronts. Routing reads the same answer, so a handle the browser was offered
// is a handle that resolves.
func (c Config) catalog() connectioncatalog.Hub {
	return connectioncatalog.Hub{
		Self:    connectioncatalog.Origin{Alias: c.ConnectionAlias, ID: c.ConnectionID, Target: c.Origin},
		Remotes: c.Connections,
	}
}

// Connection catalog metadata is available before login so the browser can
// resolve a bookmark and show that connection's sign-in page. Answering before
// authentication is safe because a catalog row carries no credential -- not a
// token, not a token path.
func (c Config) listConnection(w http.ResponseWriter) { writeCatalog(w, c.catalog()) }

func writeCatalog(w http.ResponseWriter, catalog connectioncatalog.Catalog) {
	items, err := catalog.List(context.Background())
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
