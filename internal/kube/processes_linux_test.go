package kube

import (
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseProcess(t *testing.T) {
	p, err := parseProcess(7, "7 (a (b) c) S 3 7 7 34817 7 4194560", "/cxz/tools/cxz\x00_run-as\x00--\x00sh\x00")
	if err != nil {
		t.Fatal(err)
	}
	if want := (process{pid: 7, parent: 3, tty: 34817, state: 'S', args: []string{"/cxz/tools/cxz", "_run-as", "--", "sh"}}); !reflect.DeepEqual(p, want) {
		t.Fatalf("%+v", p)
	}
	if minor(34817) != 1 {
		t.Fatal(minor(34817))
	}
	if _, err := parseProcess(7, "7 (gone)", ""); err == nil {
		t.Fatal("a truncated stat was read")
	}
}

func TestProcessesFindsItself(t *testing.T) {
	all, err := processes("/proc")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range all {
		if p.pid == os.Getpid() && p.parent == os.Getppid() {
			return
		}
	}
	t.Fatal("this process is not listed")
}

func TestBusyExec(t *testing.T) {
	cxz := func(args ...string) []string { return append([]string{"/cxz/tools/cxz"}, args...) }
	base := []process{
		{pid: 10, args: cxz("_run-as", "--user", "u", "--", "/cxz/tools/cxz", "--state", "s", "_project")},
		{pid: 11, parent: 10, args: cxz("--state", "s", "_project")},
		{pid: 12, parent: 11, args: []string{"claude"}},
		// This one, asking.
		{pid: 20, args: cxz("_run-as", "--user", "u", "--", "/cxz/tools/cxz", "_kube-idle")},
		{pid: 21, parent: 20, args: cxz("_kube-idle")},
	}
	shell := []process{
		{pid: 30, tty: 34816, args: cxz("_run-as", "--", "bash")},
		{pid: 31, parent: 30, tty: 34816, args: []string{"bash"}},
	}
	for _, v := range []struct {
		name string
		more []process
		idle time.Duration
		want string
	}{
		{name: "only the runtime"},
		{name: "a command", more: []process{{pid: 30, args: cxz("_run-as", "--", "make")}, {pid: 31, parent: 30, args: []string{"/usr/bin/make"}}}, idle: time.Hour, want: "make is running (pid 31)"},
		{name: "a finished command", more: []process{{pid: 30, state: 'Z'}}},
		{name: "a terminal just used", more: shell, idle: time.Second, want: "a terminal is in use (pid 31)"},
		{name: "a terminal left open", more: shell, idle: time.Hour},
		{name: "work in a terminal left open", more: append(shell[:2:2], process{pid: 32, parent: 31, tty: 34816, args: []string{"make"}}), idle: time.Hour, want: "a command is running in a terminal (pid 32)"},
	} {
		t.Run(v.name, func(t *testing.T) {
			got := busyExec(append(base[:len(base):len(base)], v.more...), 21, func(int) time.Duration { return v.idle }, 5*time.Minute)
			if got != v.want {
				t.Fatalf("got %q, want %q", got, v.want)
			}
		})
	}
}

func TestOnTerminal(t *testing.T) {
	all := []process{
		{pid: 30, tty: 34816, args: []string{"cxz", "_run-as", "--env", ExecIDVar + "=mine", "--", "bash"}},
		{pid: 31, parent: 30, tty: 34816, args: []string{"bash"}},
		{pid: 40, tty: 34817, args: []string{"cxz", "_run-as", "--env", ExecIDVar + "=other", "--", "bash"}},
		{pid: 41, parent: 40, tty: 34817, args: []string{"bash"}},
		{pid: 50, args: []string{"cxz", "_run-as", "--env", ExecIDVar + "=pipe", "--", "make"}},
		{pid: 51, args: []string{"daemon"}},
	}
	if got := onTerminal(all, "mine"); !reflect.DeepEqual(got, []int{30, 31}) {
		t.Fatal(got)
	}
	// Without a terminal there is nothing to hang up, and least of all
	// everything else that has none.
	for _, id := range []string{"pipe", "nobody"} {
		if got := onTerminal(all, id); got != nil {
			t.Fatal(id, got)
		}
	}
}

func TestTerminalEnv(t *testing.T) {
	if got := terminalEnv([]string{"A=b"}, "screen"); !reflect.DeepEqual(got, []string{"A=b", "TERM=screen"}) {
		t.Fatal(got)
	}
	if got := terminalEnv([]string{"TERM=vt100"}, "screen"); !reflect.DeepEqual(got, []string{"TERM=vt100"}) {
		t.Fatal(got)
	}
	if got := terminalEnv(nil, "dumb"); !reflect.DeepEqual(got, []string{"TERM=xterm"}) {
		t.Fatal(got)
	}
}

// What a person types must not answer a question cxz asked.
func TestCommandHidesTheTerminal(t *testing.T) {
	t.Setenv("TERM", "screen")
	cmd := Command(t.Context(), "-t", "pod", "sh")
	if got := cmd.Args[1:]; !reflect.DeepEqual(got, []string{"_kube-exec", "-t", "pod", "sh"}) {
		t.Fatal(got)
	}
	last := map[string]string{}
	for _, kv := range cmd.Env {
		k, v, _ := strings.Cut(kv, "=")
		last[k] = v
	}
	if last["TERM"] != "dumb" || last[terminalVar] != "screen" {
		t.Fatal(last["TERM"], last[terminalVar])
	}
}
