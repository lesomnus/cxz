//go:build !linux

package sessionfork

import "os"

func clone(_, _ *os.File) bool { return false }
