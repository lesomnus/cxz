//go:build linux

package server

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lesomnus/cxz/internal/sessionstore"
	"golang.org/x/sys/unix"
)

const (
	projectionRetryFirst = 500 * time.Millisecond
	// The reconciliation loop's own interval: retrying less often adds nothing.
	projectionRetryMax = 30 * time.Second
)

// Local journal writes wake inotify; no idle history scan or supervisor RPC.
// A cheap PID liveness check also catches SIGKILL with no final journal write.
// A session whose changed fails stays dirty and is tried again, less often each
// time; further writes to it do not bring the next attempt forward.
func observeJournals(ctx context.Context, root string, changed func(string) error) error {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), "cxz-journal-watch")
	defer f.Close()
	stop := context.AfterFunc(ctx, func() { f.Close() })
	defer stop()
	base := filepath.Join(root, "sessions")
	rootWD, err := unix.InotifyAddWatch(fd, base, unix.IN_CREATE|unix.IN_MOVED_TO)
	if err != nil {
		return err
	}
	watches := map[int]string{}
	pids := map[string]int{}
	add := func(id string) {
		// Files still arriving are not a session; its own directory follows.
		if strings.HasPrefix(id, importStaging) {
			return
		}
		path := filepath.Join(base, id)
		wd, err := unix.InotifyAddWatch(fd, path, unix.IN_MODIFY|unix.IN_CLOSE_WRITE|unix.IN_MOVED_TO|unix.IN_CREATE|unix.IN_DELETE)
		if err == nil {
			watches[wd] = id
		}
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() {
			add(e.Name())
		}
	}
	frames := make(chan []byte, 1)
	errors := make(chan error, 1)
	go func() {
		buf := make([]byte, 64*1024)
		for {
			n, err := f.Read(buf)
			if err != nil {
				errors <- err
				return
			}
			b := append([]byte(nil), buf[:n]...)
			select {
			case frames <- b:
			case <-ctx.Done():
				return
			}
		}
	}()
	dirty := map[string]bool{}
	for _, id := range watches {
		dirty[id] = true
	}
	type retry struct {
		at   time.Time
		wait time.Duration
	}
	retries := map[string]retry{}
	attempt := func(id string) bool {
		last := retries[id]
		if time.Now().Before(last.at) {
			return false
		}
		if changed(id) != nil {
			wait := min(max(2*last.wait, projectionRetryFirst), projectionRetryMax)
			retries[id] = retry{at: time.Now().Add(wait), wait: wait}
			dirty[id] = true
			return false
		}
		delete(retries, id)
		delete(dirty, id)
		return true
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	liveness := time.NewTicker(2 * time.Second)
	defer liveness.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-errors:
			if ctx.Err() != nil {
				return nil
			}
			return err
		case b := <-frames:
			for len(b) >= 16 {
				wd := int(int32(binary.NativeEndian.Uint32(b[:4])))
				mask := binary.NativeEndian.Uint32(b[4:8])
				n := int(binary.NativeEndian.Uint32(b[12:16]))
				if n > len(b)-16 {
					break
				}
				name := strings.TrimRight(string(b[16:16+n]), "\x00")
				b = b[16+n:]
				if mask&unix.IN_Q_OVERFLOW != 0 {
					for _, id := range watches {
						dirty[id] = true
					}
					continue
				}
				if wd == rootWD {
					if name != "" && mask&unix.IN_ISDIR != 0 {
						add(name)
						if !strings.HasPrefix(name, importStaging) {
							dirty[name] = true
						}
					}
					continue
				}
				// The conversation is a SQLite file now: a commit lands in its
				// write-ahead log, and the database itself changes only when
				// that log is checkpointed. Both are the signal that a session
				// moved, which the journal used to be. See cxz#278.
				if id := watches[wd]; id != "" && (name == sessionstore.Name || name == sessionstore.Name+"-wal" || name == "pid.json" || name == "session.json") {
					dirty[id] = true
				}
			}
		case <-tick.C:
			for id := range dirty {
				if !attempt(id) {
					continue
				}
				var p struct {
					Supervisor int `json:"supervisor"`
				}
				if b, err := os.ReadFile(filepath.Join(base, id, "pid.json")); err == nil && json.Unmarshal(b, &p) == nil && p.Supervisor > 0 {
					pids[id] = p.Supervisor
				}
			}
		case <-liveness.C:
			for id, pid := range pids {
				if unix.Kill(pid, 0) == unix.ESRCH {
					delete(pids, id)
					attempt(id)
				}
			}
		}
	}
}
