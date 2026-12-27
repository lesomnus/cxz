package dockerx

import (
	"errors"
	"fmt"
	"strings"
)

// Error is a docker command that failed. Its text holds what the command wrote,
// which is for a log and for the machine's own operator at a terminal. What an
// API caller is answered is [Describe]'s.
type Error struct {
	Command string // the docker command without its arguments
	Output  string
	Err     error
}

func (e *Error) Error() string {
	return fmt.Sprintf("docker %s: %v: %.4000s", e.Command, e.Err, e.Output)
}
func (e *Error) Unwrap() error { return e.Err }

// Unreachable is whether there was no container engine to ask.
func (e *Error) Unreachable() bool {
	text := strings.ToLower(e.Output)
	return strings.Contains(text, "cannot connect to the docker daemon") || strings.Contains(text, "failed to connect to the docker api")
}

// ofEngine is whether the output is the engine's or its CLI's. That of an exec
// or a run is otherwise what the program in the container said, and that
// program is cxz's or the project's own.
func (e *Error) ofEngine() bool {
	if e.Command != "exec" && e.Command != "run" {
		return true
	}
	text := strings.ToLower(e.Output)
	return e.Unreachable() || strings.Contains(text, "error response from daemon") || strings.Contains(text, "oci runtime") || strings.HasPrefix(text, "docker:") || strings.HasPrefix(text, "error: no such container")
}

func (e *Error) describe() string {
	text := strings.ToLower(e.Output)
	switch {
	case e.Unreachable():
		return "the container engine of this installation cannot be reached"
	case !e.ofEngine():
		return strings.TrimSpace(e.Output)
	case strings.Contains(text, "no space left on device"):
		return "the disk of the container engine is full"
	case strings.Contains(text, "no such container"), strings.Contains(text, "is not running"):
		return "the container is not there or not running"
	case strings.Contains(text, "no such volume"):
		return "the storage is not there"
	case strings.Contains(text, "no such image"), strings.Contains(text, "pull access denied"), strings.Contains(text, "manifest unknown"):
		return "the image is not there or may not be pulled"
	}
	return "the container engine refused docker " + e.Command + "; its own words are in the Manager's log"
}

// Description is an error as an API caller is told it.
type Description struct {
	Text string
	// Engine is whether the engine's own words were taken out, and Unreachable
	// whether that was for want of an engine to ask.
	Engine, Unreachable bool
}

// Describe puts every engine's output in err in cxz's words. ok is false where
// err has no failed docker command in it.
func Describe(err error) (out Description, ok bool) {
	if err == nil {
		return out, false
	}
	out.Text = err.Error()
	var walk func(error)
	walk = func(err error) {
		if e, is := err.(*Error); is {
			said := e.describe()
			if said == "" {
				said = fmt.Sprintf("a command in the container failed: %v", e.Err)
			}
			out.Text, ok = strings.ReplaceAll(out.Text, e.Error(), said), true
			out.Engine, out.Unreachable = out.Engine || e.ofEngine(), out.Unreachable || e.Unreachable()
			return
		}
		switch v := err.(type) {
		case interface{ Unwrap() []error }:
			for _, e := range v.Unwrap() {
				walk(e)
			}
		default:
			if next := errors.Unwrap(err); next != nil {
				walk(next)
			}
		}
	}
	walk(err)
	return out, ok
}
