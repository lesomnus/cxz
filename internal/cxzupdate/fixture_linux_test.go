package cxzupdate

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fixtureOwner names the test process to every process it starts, however many
// starts are between them. A runtime is detached from what started it on
// purpose, so neither its parent nor its session says whose it is.
const fixtureOwner = "CXZ_TEST_RUNTIME_OWNER"

// ownFixtures has copies of this executable act as runtimes, and marks them and
// all they start as this test process's.
func ownFixtures(t *testing.T) {
	t.Helper()
	start, err := ProcessStart(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CXZ_TEST_RUNTIME_CHILD", "1")
	t.Setenv(fixtureOwner, strconv.Itoa(os.Getpid())+" "+start)
}

// endWithOwner ends this fixture process once the test process is gone, for the
// ends that run no cleanup: a -timeout panic, a kill, an out-of-memory.
func endWithOwner() {
	pid, start, ok := strings.Cut(os.Getenv(fixtureOwner), " ")
	n, err := strconv.Atoi(pid)
	if !ok || err != nil {
		os.Stderr.WriteString("fixture: whose is it?\n")
		os.Exit(1)
	}
	alive := func() bool {
		now, err := ProcessStart(n)
		return err == nil && now == start
	}
	if !alive() {
		os.Exit(1)
	}
	go func() {
		for alive() {
			time.Sleep(200 * time.Millisecond)
		}
		os.Exit(1)
	}()
}

// startOwned runs c in a process group that does not outlive the test, and says
// when it has ended.
func startOwned(t *testing.T, c *exec.Cmd) <-chan struct{} {
	t.Helper()
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	waited := make(chan struct{})
	go func() { _ = c.Wait(); close(waited) }()
	t.Cleanup(func() {
		_ = syscall.Kill(-c.Process.Pid, syscall.SIGKILL)
		<-waited
	})
	return waited
}

// fixtureProcesses are those running one of the executables of root, which is
// this test's own directory.
func fixtureProcesses(root string) (pids []int) {
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	dirs, _ := os.ReadDir("/proc")
	for _, d := range dirs {
		pid, err := strconv.Atoi(d.Name())
		if err != nil {
			continue
		}
		exe, err := os.Readlink(filepath.Join("/proc", d.Name(), "exe"))
		if err == nil && strings.HasPrefix(exe, root+string(filepath.Separator)) {
			pids = append(pids, pid)
		}
	}
	return pids
}

// killFixtures ends every runtime of root, those started by the code under test
// too. One may be starting another while this looks, so it looks again.
func killFixtures(t *testing.T, root string) {
	t.Helper()
	// Not testwait: the test's context has ended by the time it cleans up.
	for end := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
		pids := fixtureProcesses(root)
		if len(pids) == 0 {
			return
		}
		if time.Now().After(end) {
			t.Error("processes of the test are still running:", pids)
			return
		}
		for _, pid := range pids {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}
