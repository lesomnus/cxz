package kube

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
)

// terminalVar carries the caller's TERM past Command, which replaces it.
const terminalVar = "CXZ_EXEC_TERM"

// ExecIDVar names a terminal inside the pod, so that it can be hung up.
const ExecIDVar = "CXZ_EXEC_ID"

// Command is this executable carrying a `docker exec` into a pod; args are
// _kube-exec's.
//
// It runs with TERM=dumb. A library cxz links asks its terminal for the
// background colour before main is reached, and then reads the answer from
// standard input for up to five seconds. That is a question for the process a
// person started. This one only passes their keys on, and what it read would
// be lost to the shell they are for.
func Command(ctx context.Context, args ...string) *exec.Cmd {
	self, err := os.Executable()
	if err != nil {
		self = "cxz"
	}
	cmd := exec.CommandContext(ctx, self, append([]string{"_kube-exec"}, args...)...)
	cmd.Env = append(os.Environ(), terminalVar+"="+os.Getenv("TERM"), "TERM=dumb")
	return cmd
}

// Hangup tells the processes on a terminal that nobody has it any more. The
// API server only drops the connection: the shell would wait in the pod for
// input that cannot come, for as long as the pod lives.
func (c *Client) Hangup(ctx context.Context, pod, id string) error {
	return c.Exec(ctx, ExecOptions{Pod: pod, Container: RuntimeContainer, Command: []string{RuntimeBinary, "_kube-hangup", id}, Stdout: io.Discard, Stderr: io.Discard})
}

func execID(env []string) string {
	for _, kv := range env {
		if id, ok := strings.CutPrefix(kv, ExecIDVar+"="); ok {
			return id
		}
	}
	return ""
}

// terminalEnv is the environment of a command on a terminal: it always names
// the terminal, because quietTerminal hides it from what starts the command.
func terminalEnv(env []string, term string) []string {
	for _, kv := range env {
		if strings.HasPrefix(kv, "TERM=") {
			return env
		}
	}
	if term == "" || term == "dumb" {
		term = "xterm" // what a container's terminal is by default
	}
	return append(env, "TERM="+term)
}

// quietTerminal keeps the cxz that wraps a command in the pod from asking the
// terminal, for Command's reason. A pod exec cannot set the environment, and
// an image a terminal opens in has sh.
func quietTerminal(command []string) []string {
	return append([]string{"sh", "-c", `TERM=dumb exec "$0" "$@"`}, command...)
}
