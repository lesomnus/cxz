package server

import (
	"context"

	"github.com/lesomnus/payday/grpcx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/status"
)

// servingOptions is what both listeners are built from: payday's chain, with
// cxz's rule about its own errors beneath it.
//
// payday answers an error that carries no status as `Internal`, "the server
// failed to answer this; it is on its log", so that a store's words never reach
// a stranger. cxz's callers are the installation's own operator, and most of
// what a workspace, an agent or Docker refuses is a plain error whose words are
// the explanation: the CLI, the TUI and the browser's error center show them.
// So such an error leaves here as the status gRPC itself makes of it, which is
// what callers have always been answered, and payday passes a status as it is.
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
	return status.FromContextError(err).Err()
}
