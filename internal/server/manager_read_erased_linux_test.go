package server

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// A Manager goes on listing a session until its erase is over, and with Docker
// it reads the session's store itself. See cxz#578.
func TestAManagerFindsAnErasedSessionGone(t *testing.T) {
	owner := strings.Repeat("0123456789ab", 2)
	for kind, address := range map[string]string{"docker": "127.73.48.3:7348", "kubernetes": "127.73.48.4:7348"} {
		t.Run(kind, func(t *testing.T) {
			t.Setenv("CXZ_PROJECT_ID", "")
			t.Setenv("CXZ_OWNER", owner)
			t.Setenv("CXZ_BACKEND", "")
			runtime := newFollowedRuntime(t, address)
			runtime.record(t, core.Event{Kind: "assistant", Text: "said"}, core.Event{Kind: "state", Text: "stopped"})
			m := runtime.manager(t, kind, owner)
			client := servedSessions(t, &Server{manager: m})
			ctx, id := t.Context(), runtime.id
			reads := map[string]func(context.Context) error{
				"History": func(ctx context.Context) error {
					_, err := client.History(ctx, &api.WatchRequest{SessionId: id})
					return err
				},
				"Transcript": func(ctx context.Context) error {
					_, err := client.Transcript(ctx, &api.TranscriptRequest{SessionId: id})
					return err
				},
				"EventDetails": func(ctx context.Context) error {
					_, err := client.EventDetails(ctx, &api.EventDetailsRequest{SessionId: id, Seq: 2})
					return err
				},
				"Background": func(ctx context.Context) error {
					_, err := client.Background(ctx, &api.SessionRef{Id: id})
					return err
				},
				"Watch": func(ctx context.Context) error {
					stream, err := client.Watch(ctx, &api.WatchRequest{SessionId: id})
					if err == nil {
						_, err = stream.Recv()
					}
					return err
				},
			}
			gone := func(when string) {
				for name, read := range reads {
					if got := status.Convert(read(ctx)); got.Code() != codes.NotFound || !strings.EqualFold(got.Message(), "session not found") {
						t.Errorf("%s of a session %s answered %v %q", name, when, got.Code(), got.Message())
					}
				}
			}
			failure := errors.New("directory not empty")
			runtime.erased = func() error {
				gone("being erased")
				return failure
			}
			runtime.start(t)
			if _, err := m.Sessions(ctx); err != nil {
				t.Fatal(err)
			}
			for name, read := range reads {
				if err := read(ctx); err != nil {
					t.Fatal(name, err)
				}
			}
			// The runtime lets go of a session before it takes its files.
			if _, err := m.EraseSession(ctx, &api.SessionEraseInput{SessionId: id}); err == nil {
				t.Fatal("the runtime's failure was lost")
			}
			gone("whose erase failed")
			failure = nil
			if _, err := m.EraseSession(ctx, &api.SessionEraseInput{SessionId: id, ProjectId: runtime.project}); err != nil {
				t.Fatal(err)
			}
			gone("erased")
			if _, err := client.Get(ctx, &api.SessionRef{Id: id}); status.Code(err) != codes.NotFound {
				t.Errorf("Get of an erased session answered %v", err)
			}
		})
	}
}
