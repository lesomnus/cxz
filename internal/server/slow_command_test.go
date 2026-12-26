package server

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
)

// A supervisor that took longer than five seconds to record a message, as one
// on a busy disk does, had it reported as refused although it was delivered.
func TestACommandOutlastsASlowAnswer(t *testing.T) {
	s, m, _ := projectionFixture(t)
	sock := core.Socket(s.root, m.ID)
	if err := os.MkdirAll(filepath.Dir(sock), 0700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var asked atomic.Int32
	var mu sync.Mutex // the handler writes ids while the test reads them
	var ids [2]string
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var c core.Command
		_ = json.NewDecoder(r.Body).Decode(&c)
		n := asked.Add(1)
		if n > 2 {
			return
		}
		mu.Lock()
		ids[n-1] = c.ClientID
		mu.Unlock()
		if n == 1 {
			<-r.Context().Done() // carried out, and answered too late
			return
		}
		_ = json.NewEncoder(w).Encode(core.Receipt{ClientID: c.ClientID, Status: "accepted"})
	})}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()
	got, err := s.Send(t.Context(), &api.Input{SessionId: m.ID, RunId: "run", ClientId: "message", Text: "hello"})
	if err != nil || got.Status != "accepted" {
		t.Fatal("a message the session took was reported as refused:", got, err)
	}
	mu.Lock()
	seen := ids
	mu.Unlock()
	if asked.Load() != 2 || seen != [2]string{"message", "message"} {
		t.Fatal("not the same command asked again:", asked.Load(), seen)
	}
}
