//go:build !windows

package networkservices

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// stallingDocker is a Docker whose `run` creates the container late, whether or
// not the client that asked is still there, and never starts it.
func stallingDocker(t *testing.T) (created string) {
	t.Helper()
	bin := t.TempDir()
	created = filepath.Join(bin, "holder")
	t.Setenv("FIXTURE_HOLDER", created)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	script := `#!/bin/sh
case "$1" in
 inspect) if [ "$2" = manager ]; then
            printf '[{"Id":"manager","Config":{"Image":"image:new","Labels":{"cxz.owner":"owner","cxz.role":"daemon"}},"State":{"Running":true},"Mounts":[{"Type":"volume","Name":"state","Destination":"/var/lib/cxz"}]}]'
            exit 0
          fi
          if [ "$2" = stale ] || [ "$2" = recent ]; then
            when=2020-01-01T00:00:00Z; [ "$2" = recent ] && when=$FIXTURE_NOW
            printf '[{"Id":"%s","Created":"%s","Config":{"Labels":{"cxz.owner":"owner","cxz.role":"network-lock"}},"State":{"Status":"created"}}]' "$2" "$when"
            exit 0
          fi
          [ -e "$FIXTURE_HOLDER" ] || { echo "Error: No such object: $2" >&2; exit 1; }
          printf '[{"Id":"holder","Config":{}}]';;
 ps) [ -n "$FIXTURE_NOW" ] && printf 'stale\nrecent\n';;
 rm) [ "$3" = stale ] && touch "$FIXTURE_HOLDER.swept"
     [ "$3" = recent ] && touch "$FIXTURE_HOLDER.wrong"
     rm -f "$FIXTURE_HOLDER";;
 run) if [ "$FIXTURE_BUSY" = 1 ]; then exit 73; fi
      (sleep 1; touch "$FIXTURE_HOLDER") </dev/null >/dev/null 2>&1 &
      exec sleep 60;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return created
}

func shortWaits(t *testing.T) {
	t.Helper()
	lock, start := lockWait, startWait
	t.Cleanup(func() { lockWait, startWait = lock, start })
	lockWait, startWait = 100*time.Millisecond, 100*time.Millisecond
}

func TestStalledLockHolderIsNotLeftBehind(t *testing.T) {
	created := stallingDocker(t)
	shortWaits(t)
	if _, _, err := LockHost(t.Context(), "manager", "owner"); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	// Longer than the engine takes to create what it was asked for.
	time.Sleep(1500 * time.Millisecond)
	if _, err := os.Stat(created); !os.IsNotExist(err) {
		t.Fatal("the holder that Docker created late was left behind", err)
	}
}

func TestLockHeldElsewhereIsBusy(t *testing.T) {
	stallingDocker(t)
	t.Setenv("FIXTURE_BUSY", "1")
	started := time.Now()
	_, _, err := LockHost(t.Context(), "manager", "owner")
	if !errors.Is(err, ErrBusy) || strings.Contains(err.Error(), "EOF") {
		t.Fatal(err)
	}
	if time.Since(started) > 5*time.Second {
		t.Fatal("waited for a holder that had already answered")
	}
}

func TestLockRemovesOnlyOldHoldersThatNeverStarted(t *testing.T) {
	created := stallingDocker(t)
	t.Setenv("FIXTURE_BUSY", "1")
	t.Setenv("FIXTURE_NOW", time.Now().UTC().Format(time.RFC3339))
	_, _, _ = LockHost(t.Context(), "manager", "owner")
	if _, err := os.Stat(created + ".swept"); err != nil {
		t.Fatal("an old holder was kept", err)
	}
	if _, err := os.Stat(created + ".wrong"); err == nil {
		t.Fatal("a holder that may be another client's was removed")
	}
}

// The manager's own refresh is what a caller most often waits for.
func TestLockOutlastsTheManagersRefresh(t *testing.T) {
	if lockWait < 60*time.Second || startWait < 20*time.Second {
		t.Fatal(lockWait, startWait)
	}
}
