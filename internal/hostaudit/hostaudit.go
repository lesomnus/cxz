// Package hostaudit keeps who changed the host's settings from a browser, in
// the installation's state directory. A gateway's log goes with its container.
package hostaudit

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Env names the directory in the gateway's container. An older image ignores it.
const Env = "CXZ_WEB_AUDIT_DIR"

// maxSize is of one file. There is one more of each kind, with what was before.
const maxSize = 1 << 20

// Changes and refusals are kept apart, so that no number of refusals pushes out
// a change.
var kinds = []string{"changes", "refusals"}

// Dir is where an installation keeps it.
func Dir(root string) string { return filepath.Join(root, "web-audit") }

// Entry is one request to change the host.
type Entry struct {
	Time time.Time `json:"time"`
	// At is the installation it was for: this one, or a connection of it.
	At   string `json:"at"`
	Who  string `json:"who"`
	From string `json:"from"`
	// Method and Path are what was asked, and Status is the answer.
	Method string `json:"method"`
	Path   string `json:"path"`
	Status int    `json:"status"`
	// What is the change in words. Without it nothing was changed.
	What string `json:"what,omitempty"`
	// Refused is one that was not done though What says what it was.
	Refused bool `json:"refused,omitempty"`
}

func (e Entry) kind() string {
	if e.Refused || e.What == "" && e.Status >= 400 {
		return kinds[1]
	}
	return kinds[0]
}

func files(dir, kind string) (now, before string) {
	now = filepath.Join(dir, kind+".jsonl")
	return now, now + ".1"
}

// Prepare makes the files. Whoever writes them later may be another user, such
// as the one of a container, and would own what it made.
func Prepare(root string) (string, error) {
	dir, err := filepath.Abs(Dir(root))
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return "", fmt.Errorf("the audit directory must be private: %s", dir)
	}
	for _, kind := range kinds {
		now, before := files(dir, kind)
		for _, name := range []string{now, before} {
			f, err := open(name, os.O_WRONLY|os.O_CREATE)
			if err != nil {
				return "", err
			}
			if err = f.Close(); err != nil {
				return "", err
			}
		}
	}
	return dir, nil
}

// Log appends to the files in a directory.
type Log struct {
	dir string
	mu  sync.Mutex
}

// Open is the log in dir, or nil for none.
func Open(dir string) *Log {
	if dir == "" {
		return nil
	}
	return &Log{dir: dir}
}

// Append writes an entry through to the disk.
func (l *Log) Append(e Entry) error {
	for _, field := range []*string{&e.At, &e.Who, &e.From, &e.Method, &e.Path, &e.What} {
		if *field = strings.ToValidUTF8(*field, "?"); len(*field) > 1000 {
			*field = strings.ToValidUTF8((*field)[:1000], "") + "…"
		}
	}
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	l.mu.Lock()
	defer l.mu.Unlock()
	now, before := files(l.dir, e.kind())
	f, err := open(now, os.O_RDWR|os.O_APPEND|os.O_CREATE)
	if err != nil {
		return err
	}
	defer f.Close()
	// A gateway in a terminal may be writing the same file.
	unlock, err := lock(f)
	if err != nil {
		return err
	}
	defer unlock()
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if size > 0 && size+int64(len(line)) > maxSize {
		if err = rotate(f, before); err != nil {
			return err
		}
		size = 0
	}
	if size > 0 {
		// One that was cut short must not take this one with it.
		last := make([]byte, 1)
		if _, err = f.ReadAt(last, size-1); err != nil {
			return err
		}
		if last[0] != '\n' {
			line = append([]byte{'\n'}, line...)
		}
	}
	if _, err = f.Write(line); err != nil {
		return err
	}
	return f.Sync()
}

// rotate copies rather than renames, since both files are to stay whose they are.
func rotate(f *os.File, before string) error {
	old, err := open(before, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return err
	}
	defer old.Close()
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if _, err = io.Copy(old, f); err != nil {
		return err
	}
	if err = old.Sync(); err != nil {
		return err
	}
	return f.Truncate(0)
}

// Read is the last n entries of an installation, the oldest first.
func Read(root string, n int) ([]Entry, error) {
	out := []Entry{}
	for _, kind := range kinds {
		now, before := files(Dir(root), kind)
		for _, name := range []string{before, now} {
			f, err := open(name, os.O_RDONLY)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			// One line has all its fields escaped at worst.
			lines := bufio.NewScanner(io.LimitReader(f, 2*maxSize))
			lines.Buffer(nil, 64<<10)
			for lines.Scan() {
				var e Entry
				// A line that was cut short is no entry.
				if json.Unmarshal(bytes.TrimSpace(lines.Bytes()), &e) == nil && !e.Time.IsZero() {
					out = append(out, e)
				}
			}
			err = lines.Err()
			f.Close()
			if err != nil {
				return nil, err
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Entry) int { return a.Time.Compare(b.Time) })
	return out[max(0, len(out)-n):], nil
}
