package sessionfork

import (
	"os"

	"golang.org/x/sys/unix"
)

// clone makes out share in's blocks, on a filesystem that can (btrfs, XFS).
// The files stay independent: whichever is written later gets its own blocks,
// which is what a hard link would not give. Any refusal means "copy it
// instead", and a refused clone has written nothing.
func clone(out, in *os.File) bool {
	return unix.IoctlFileClone(int(out.Fd()), int(in.Fd())) == nil
}
