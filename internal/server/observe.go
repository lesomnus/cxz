package server

import (
	"context"
	"fmt"
	"io"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// projectionBudget is how long one session's projection may take before the
// observer moves on to the others and comes back to it.
const projectionBudget = 3 * time.Second

// projectChanged projects a session whose files changed. An error means the
// session's listed state is still the old one, and the observer retries it.
//
// A session this server no longer has is not an error: erasing one changes the
// files the observer watches. Neither is a directory that is not a session,
// such as the staging directory of an import.
func (s *Server) projectChanged(ctx context.Context, id string, refresh func(context.Context, string) error, log io.Writer) error {
	if !validID.MatchString(id) {
		return nil
	}
	work, cancel := context.WithTimeout(ctx, projectionBudget)
	defer cancel()
	start := time.Now()
	err := refresh(work, id)
	if err == nil {
		return nil
	}
	if status.Code(err) == codes.NotFound {
		// The projection looks up more than the session, so ask which is gone.
		if _, e := s.manifest(work, id); status.Code(e) == codes.NotFound {
			return nil
		}
	}
	if ctx.Err() == nil {
		fmt.Fprintf(log, "session projection: session %s not updated after %s, will retry: %v\n", id, time.Since(start).Round(time.Millisecond), err)
	}
	return err
}
