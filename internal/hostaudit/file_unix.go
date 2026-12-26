//go:build !windows

package hostaudit

import (
	"os"
	"syscall"
)

// open takes no symbolic link: whoever writes may be root in a container.
func open(name string, flags int) (*os.File, error) {
	return os.OpenFile(name, flags|syscall.O_NOFOLLOW, 0600)
}

func lock(f *os.File) (func(), error) {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return nil, err
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }, nil
}
