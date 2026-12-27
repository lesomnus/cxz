//go:build !windows

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/lesomnus/xli"
	"golang.org/x/sys/unix"
)

// canLogIn says whether a person is there to open a URL and paste a code back.
func canLogIn(c *xli.Command) bool {
	return onTerminal(c.ReadCloser) && onTerminal(c.ErrWriter) && !exitOnError(c)
}

// openURL introduces a login that is done in a browser.
const openURL = "Open the URL below in a browser. If it gives you a code, paste it here and press Enter; it is not shown."

// terminalLogin runs a provider's login on another machine from this terminal.
// What the provider prints goes to stderr, so that a command's result stays
// alone on stdout, and what is typed goes to the provider without being shown.
func terminalLogin(ctx context.Context, c *xli.Command, intro string, login func(context.Context, io.ReadCloser, io.Writer) error) error {
	in, ok := c.ReadCloser.(*os.File)
	if !ok || !canLogIn(c) {
		return fmt.Errorf("a login needs a terminal")
	}
	fd := int(in.Fd())
	before, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return err
	}
	hidden := *before
	hidden.Lflag = hidden.Lflag&^unix.ECHO | unix.ICANON | unix.ISIG
	hidden.Iflag |= unix.ICRNL
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, &hidden); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	read, write := io.Pipe()
	done := make(chan struct{})
	// The reader is gone before the terminal is whoever's comes next.
	defer func() {
		cancel()
		read.Close()
		<-done
		unix.IoctlSetTermios(fd, unix.TCSETS, before)
	}()
	go func() {
		defer close(done)
		write.CloseWithError(readLines(ctx, fd, func(line []byte) error {
			// Enter is not echoed either.
			fmt.Fprintln(c.ErrWriter)
			_, err := write.Write(line)
			return err
		}))
	}()
	if intro != "" {
		fmt.Fprintln(c.ErrWriter, intro)
	}
	err = login(ctx, read, &plainWriter{w: c.ErrWriter})
	fmt.Fprintln(c.ErrWriter)
	if ctx.Err() != nil {
		return fmt.Errorf("login canceled")
	}
	return err
}

// readLines hands over what is typed, a line at a time, until ctx ends.
func readLines(ctx context.Context, fd int, line func([]byte) error) error {
	b := make([]byte, 4096)
	defer clear(b)
	for ctx.Err() == nil {
		n, err := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, 50)
		if err == unix.EINTR || err == nil && n == 0 {
			continue
		}
		if err == nil {
			n, err = unix.Read(fd, b)
		}
		if err == unix.EINTR || err == unix.EAGAIN {
			continue
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.EOF
		}
		if err := line(b[:n]); err != nil {
			return err
		}
	}
	return ctx.Err()
}

// plainWriter passes on text without what would act on a terminal, whichever
// way the escape sequences are divided between writes.
type plainWriter struct {
	w       io.Writer
	in      byte   // 0 text, or the byte that opened the sequence it is in
	partial []byte // of a character
}

func (p *plainWriter) Write(b []byte) (int, error) {
	var out strings.Builder
	for _, v := range b {
		switch p.in {
		case 0x1b:
			switch {
			case v == '[' || v == ']':
				p.in = v
			case strings.IndexByte("PX^_", v) >= 0:
				p.in = ']'
			case v < 0x20 || v > 0x2f:
				p.in = 0
			}
			continue
		case '[':
			if v >= 0x40 && v <= 0x7e {
				p.in = 0
			}
			continue
		case ']': // to BEL, or to ESC \, whose last byte the first case takes
			if v == 0x07 {
				p.in = 0
			} else if v == 0x1b {
				p.in = 0x1b
			}
			continue
		}
		if v == 0x1b {
			p.in, p.partial = v, nil
			continue
		}
		p.partial = append(p.partial, v)
		if utf8.FullRune(p.partial) {
			out.WriteString(plainText(strings.ToValidUTF8(string(p.partial), "\uFFFD")))
			p.partial = p.partial[:0]
		}
	}
	if _, err := io.WriteString(p.w, out.String()); err != nil {
		return 0, err
	}
	return len(b), nil
}
