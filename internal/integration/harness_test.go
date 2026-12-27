package integration

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// What these tests start outlives them by design: a supervisor leaves the
// manager's process group so that a manager can be replaced, and an agent has a
// group of its own. Cleanups do not run when a test times out or panics, so a
// process of its own watches this one and ends what it left.

const (
	reaperEnv = "CXZ_TEST_REAPER"
	// ownedEnv is inherited by all that a test starts, and says whose it is.
	ownedEnv = "CXZ_TEST_OWNED"
)

func TestMain(m *testing.M) {
	if os.Getenv(shimEnv) != "" {
		dockerShim(os.Args[1:])
	}
	if root := os.Getenv(reaperEnv); root != "" {
		// Ends with the test process, however that ends.
		_, _ = io.Copy(io.Discard, os.Stdin)
		if err := reap(root); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// ownedRoot is a directory for a test to keep its state in. The directory, and
// every process started from a binary in it or with this test's environment, are
// gone when the test is.
func ownedRoot(t *testing.T, pattern string) string {
	t.Helper()
	// Short paths are intentional: Linux Unix sockets have a 108-byte path limit.
	root, err := os.MkdirTemp("", pattern)
	if err != nil {
		t.Fatal(err)
	}
	if root, err = filepath.EvalSymlinks(root); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	reaper := exec.Command(exe)
	reaper.Env = append(os.Environ(), reaperEnv+"="+root)
	// Out of reach of what ends this process's group, and holding no output of
	// it open: `go test` waits for whoever does.
	reaper.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	alive, err := reaper.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = reaper.Start(); err != nil {
		os.RemoveAll(root)
		t.Fatal(err)
	}
	t.Cleanup(func() {
		alive.Close()
		if err := reaper.Wait(); err != nil {
			t.Error("what the test started was not cleaned up:", err)
		}
	})
	t.Setenv(ownedEnv, root)
	return root
}

// reap ends every process of root and removes it.
func reap(root string) error {
	var left []int
	for range 500 {
		// Again until there are none: one may have been starting another.
		if left = owned(root); len(left) == 0 {
			return os.RemoveAll(root)
		}
		for _, pid := range left {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("processes of %s survived: %v", root, left)
}

// owned are the live processes of root. Only Linux says enough about other
// processes to tell; elsewhere the tests' own cleanups are all there is.
func owned(root string) []int {
	entries, _ := os.ReadDir("/proc")
	var out []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		dir := filepath.Join("/proc", e.Name())
		// A binary that was replaced or removed keeps its path here.
		exe, _ := os.Readlink(filepath.Join(dir, "exe"))
		env, _ := os.ReadFile(filepath.Join(dir, "environ"))
		marked := bytes.Contains(append([]byte{0}, env...), []byte("\x00"+ownedEnv+"="+root+"\x00"))
		// The next test's reaper inherits nothing, but one running beside this
		// test's would be marked by it and has its own work to do.
		if bytes.Contains(env, []byte(reaperEnv+"=")) {
			continue
		}
		if marked || strings.HasPrefix(exe, root+string(filepath.Separator)) {
			out = append(out, pid)
		}
	}
	return out
}
