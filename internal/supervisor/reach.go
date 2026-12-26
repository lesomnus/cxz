package supervisor

import (
	"errors"
	"io"
	"io/fs"
	"syscall"
)

// Unreachable reports an error from Call that means nothing is listening on the
// session's socket. A supervisor that cannot be reached is not a supervisor
// that is busy: there is no agent running, whatever the last recorded state
// says, and treating the two alike let one dead session block every update of
// an installation -- and made `session stop` impossible, because stopping also
// goes through this socket. See cxz#223.
func Unreachable(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, fs.ErrNotExist)
}

// Disconnected reports an error from Call that means a supervisor accepted the
// call and its connection closed before the answer: it was exiting. Unlike a
// timeout, that is a reason to look again rather than to assume it is busy.
func Disconnected(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}

// Unanswered reports an error from Call that means the time to answer ran out.
// Whether the supervisor did what it was asked is not known.
func Unanswered(err error) bool {
	var timeout interface{ Timeout() bool }
	return errors.As(err, &timeout) && timeout.Timeout()
}
