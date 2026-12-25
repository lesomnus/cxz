package attach

import (
	"errors"
	"io"
	"net"
	"os"
	"strings"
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

// Closing a connection whose peer stopped reading ends the write that waits for
// it, rather than waiting too. Once Close is settled nothing touches the writer.
func TestCloseEndsAStalledWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pr, pw := io.Pipe()
		defer pr.Close()
		aborted := false
		in, _ := io.Pipe()
		c := newStreamConn(in, pw, nil, in.Close)
		c.abort = func() error { aborted = true; return pw.Close() }
		wrote := make(chan error, 1)
		go func() {
			_, err := c.Write([]byte("nobody reads this"))
			wrote <- err
		}()
		synctest.Wait()
		start := time.Now()
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
		c.settle()
		if !aborted || time.Since(start) != 0 {
			t.Fatal("waited", aborted, time.Since(start))
		}
		if err := <-wrote; err == nil {
			t.Fatal("a write nobody read succeeded")
		}
		if _, err := c.Write([]byte("late")); !errors.Is(err, net.ErrClosed) {
			t.Fatal("wrote after close", err)
		}
	})
}

// What is left to read is not handed out after Close, a Read that waits returns
// then rather than when the stream under it ends, and both say it was closed.
func TestReadIsRefusedOnceClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pr, pw := io.Pipe()
		defer pw.Close()
		// The stream does not end by being closed here, only after the test.
		defer pr.Close()
		c := newStreamConn(pr, io.Discard, nil, nil)
		go io.WriteString(pw, "abc")
		buf := make([]byte, 1)
		if n, err := c.Read(buf); n != 1 || err != nil {
			t.Fatal(n, err)
		}
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
		if n, err := c.Read(buf); n != 0 || !errors.Is(err, net.ErrClosed) {
			t.Fatalf("read %d after close, %v", n, err)
		}

		waiting := newStreamConn(pr, io.Discard, nil, nil)
		got := make(chan error, 1)
		go func() { _, err := waiting.Read(buf); got <- err }()
		synctest.Wait()
		_ = waiting.Close()
		synctest.Wait()
		select {
		case err := <-got:
			if !errors.Is(err, net.ErrClosed) {
				t.Fatal("a waiting read did not say it was closed", err)
			}
		default:
			t.Fatal("a waiting read outlived Close")
		}
	})
}

// With no write under way there is nothing to abort, and the stream ends in
// order.
func TestCloseDoesNotAbortAnIdleStream(t *testing.T) {
	c := newStreamConn(strings.NewReader(""), io.Discard, nil, nil)
	c.abort = func() error { t.Error("aborted"); return nil }
	if _, err := c.Write([]byte("all of it")); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(c.Close(), c.Close()); err != nil {
		t.Fatal(err)
	}
	c.settle()
}
