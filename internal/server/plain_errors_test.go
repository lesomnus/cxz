package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/observe"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type failingHealth struct {
	healthpb.UnimplementedHealthServer
	err error
}

func (f failingHealth) Check(context.Context, *healthpb.HealthCheckRequest) (*healthpb.HealthCheckResponse, error) {
	return nil, f.err
}

func (f failingHealth) Watch(*healthpb.HealthCheckRequest, grpc.ServerStreamingServer[healthpb.HealthCheckResponse]) error {
	return f.err
}

// What a workspace or an agent refused is a plain error, and its words are what
// the operator has to act on. They reach the client, on calls and on streams, and
// the call is recorded with the code that reached it.
func TestPlainErrorsKeepTheirWords(t *testing.T) {
	refused := status.Error(codes.FailedPrecondition, "stop the session first")
	for _, c := range []struct {
		name string
		err  error
		code codes.Code
		text string
	}{
		{"plain", errors.New("workspace must be a directory"), codes.Unknown, "workspace must be a directory"},
		{"status", refused, codes.FailedPrecondition, "stop the session first"},
		{"wrapped status", fmt.Errorf("open project: %w", refused), codes.FailedPrecondition, "open project: rpc error: code = FailedPrecondition desc = stop the session first"},
		{"no engine", fmt.Errorf("retained storage unavailable: %w", &dockerx.Error{Command: "volume", Output: "failed to connect to the docker API at unix:///var/run/docker.sock", Err: errors.New("exit status 1")}), codes.Unavailable, "retained storage unavailable: the container engine of this installation cannot be reached"},
		{"engine", errors.Join(errors.New("first"), &dockerx.Error{Command: "volume", Output: "Error response from daemon: get x: no such volume", Err: errors.New("exit status 1")}), codes.Unknown, "first\nthe storage is not there"},
		{"in a container", &dockerx.Error{Command: "exec", Output: "file is not UTF-8 text\n", Err: errors.New("exit status 1")}, codes.Unknown, "file is not UTF-8 text"},
		{"context", fmt.Errorf("docker exec: %w", context.DeadlineExceeded), codes.DeadlineExceeded, "docker exec: context deadline exceeded"},
	} {
		t.Run(c.name, func(t *testing.T) {
			watching := observe.New("")
			g := grpc.NewServer(servingOptions(t.Context(), watching)...)
			defer g.Stop()
			healthpb.RegisterHealthServer(g, failingHealth{err: c.err})
			listener := bufconn.Listen(1 << 20)
			go g.Serve(listener)
			conn, err := grpc.NewClient("passthrough:///fixture", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			client := healthpb.NewHealthClient(conn)
			_, err = client.Check(t.Context(), &healthpb.HealthCheckRequest{})
			if got := status.Convert(err); got.Code() != c.code || got.Message() != c.text {
				t.Fatalf("call answered %v", err)
			}
			stream, err := client.Watch(t.Context(), &healthpb.HealthCheckRequest{})
			if err != nil {
				t.Fatal(err)
			}
			_, err = stream.Recv()
			if got := status.Convert(err); got.Code() != c.code || got.Message() != c.text {
				t.Fatalf("stream ended with %v", err)
			}
			got := watching.Records(time.Time{}, "", 0)
			if len(got) != 2 || got[0].Code != c.code.String() || got[1].Code != c.code.String() {
				t.Fatalf("recorded %v", got)
			}
		})
	}
}
