package attach

import (
	"errors"
	"io"
	"os"
	"testing"
	"testing/synctest"
	"time"
)

func TestAStreamsReadDeadlineLosesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pr, pw := io.Pipe()
		c := newStreamConn(pr, io.Discard, nil, pr.Close)
		defer c.Close()
		buf := make([]byte, 2)
		read := func(want string, wantErr error) {
			t.Helper()
			n, err := c.Read(buf)
			if string(buf[:n]) != want || !errors.Is(err, wantErr) {
				t.Fatalf("got %q, %v, want %q, %v", buf[:n], err, want, wantErr)
			}
		}

		// Set while a read waits, already in the past, as a hijack does.
		go func() {
			time.Sleep(time.Second)
			_ = c.SetReadDeadline(time.Unix(1, 0))
		}()
		read("", os.ErrDeadlineExceeded)
		read("", os.ErrDeadlineExceeded)

		// One that comes by itself, moved further off while a read waits.
		start := time.Now()
		_ = c.SetReadDeadline(start.Add(time.Second))
		go func() {
			time.Sleep(time.Second / 2)
			_ = c.SetReadDeadline(start.Add(3 * time.Second))
		}()
		read("", os.ErrDeadlineExceeded)
		if d := time.Since(start); d != 3*time.Second {
			t.Fatalf("gave up after %v", d)
		}

		// What came for the reads that gave up is still there, and in order.
		_ = c.SetReadDeadline(time.Time{})
		go func() {
			_, _ = io.WriteString(pw, "abc")
			_, _ = io.WriteString(pw, "d")
			pw.Close()
		}()
		read("ab", nil)
		read("c", nil)
		read("d", nil)
		read("", io.EOF)
		read("", io.EOF)
	})
}
