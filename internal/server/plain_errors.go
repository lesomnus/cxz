package server

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/payday/grpcx"
	"github.com/ncruces/go-sqlite3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// servingOptions is what both listeners are built from: payday's chain, with
// cxz's rule about its own errors beneath it.
//
// payday answers an error that carries no status as `Internal`, "the server
// failed to answer this; it is on its log", so that a store's words never reach
// a stranger. cxz's callers are the installation's own operator, and most of
// what a workspace or an agent refuses is a plain error whose words are the
// explanation: the CLI, the TUI and the browser's error center show them.
// So such an error leaves here as the status gRPC itself makes of it, which is
// what callers have always been answered, and payday passes a status as it is.
//
// A container engine's words are not among them: they are about its API and its
// sockets, and say nothing of what was asked of cxz. They go to the log, and the
// caller is told in cxz's.
//
// Nor is what the system said to SQLite, which names the file in the state
// directory it was said about. The caller keeps SQLite's own words, and the log
// has both.
func servingOptions(ctx context.Context) []grpc.ServerOption {
	return append(grpcx.ServerOptions(ctx), grpc.ChainUnaryInterceptor(plainErrorsUnary), grpc.ChainStreamInterceptor(plainErrorsStream))
}

func plainErrorsUnary(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	v, err := next(ctx, req)
	return v, plainError(err)
}

func plainErrorsStream(srv any, stream grpc.ServerStream, _ *grpc.StreamServerInfo, next grpc.StreamHandler) error {
	return plainError(next(srv, stream))
}

func plainError(err error) error {
	if _, ok := status.FromError(err); ok {
		return err
	}
	if out := status.FromContextError(err); out.Code() != codes.Unknown {
		return out.Err()
	}
	if said, ok := dockerx.Describe(err); ok {
		if said.Engine {
			slog.Error("container engine", "error", err)
		}
		if said.Unreachable {
			return status.Error(codes.Unavailable, said.Text)
		}
		return status.Error(codes.Unknown, said.Text)
	}
	var stored *sqlite3.Error
	if errors.As(err, &stored) && stored.Unwrap() != nil {
		slog.Error("database", "error", err)
		return status.Error(codes.Unknown, strings.ReplaceAll(err.Error(), ": "+stored.Unwrap().Error(), ""))
	}
	return status.FromContextError(err).Err()
}
