package kube

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func init() { Helpers["_kube-hangup"] = hangup }

// process is what /proc says of one process of this container.
type process struct {
	pid, parent, tty int
	state            byte
	args             []string
}

// processes lists this container's own. A project's pod shares one process
// namespace, so /proc has the sidecars and the pause container as well; they
// are in other cgroups.
func processes(proc string) ([]process, error) {
	own, err := os.ReadFile(filepath.Join(proc, "self", "cgroup"))
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(proc)
	if err != nil {
		return nil, err
	}
	var out []process
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := filepath.Join(proc, e.Name())
		group, err := os.ReadFile(filepath.Join(dir, "cgroup"))
		if err != nil || string(group) != string(own) {
			continue
		}
		stat, err := os.ReadFile(filepath.Join(dir, "stat"))
		if err != nil {
			continue // it has exited
		}
		cmdline, _ := os.ReadFile(filepath.Join(dir, "cmdline"))
		p, err := parseProcess(pid, string(stat), string(cmdline))
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func parseProcess(pid int, stat, cmdline string) (process, error) {
	p := process{pid: pid}
	// The name is in parentheses and may hold anything, parentheses included.
	fields := strings.Fields(stat[strings.LastIndexByte(stat, ')')+1:])
	if len(fields) < 5 {
		return p, fmt.Errorf("unreadable stat of process %d", pid)
	}
	p.state = fields[0][0]
	p.parent, _ = strconv.Atoi(fields[1])
	p.tty, _ = strconv.Atoi(fields[4])
	if cmdline != "" {
		p.args = strings.Split(strings.TrimSuffix(cmdline, "\x00"), "\x00")
	}
	return p, nil
}

func (p process) runAs() bool { return len(p.args) > 1 && p.args[1] == "_run-as" }

// Execs names a command somebody runs in this container that would be lost
// with it, or is empty. The project's sessions are not among them: they are
// the runtime's, which answers for them itself.
//
// Such a command has no parent here, as an exec comes from outside. On a
// terminal it is the shell, and an open shell alone is not work: it counts
// while something runs in it, or if anything was typed or shown within quiet.
func Execs(quiet time.Duration) (string, error) {
	all, err := processes("/proc")
	if err != nil {
		return "", err
	}
	return busyExec(all, os.Getpid(), func(tty int) time.Duration {
		// The kernel notes terminal reads and writes on the device.
		info, err := os.Stat(fmt.Sprintf("/dev/pts/%d", minor(tty)))
		if err != nil {
			return 0
		}
		used := info.ModTime()
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			if read := time.Unix(st.Atim.Unix()); read.After(used) {
				used = read
			}
		}
		return time.Since(used)
	}, quiet), nil
}

// minor is a device number's minor part: the N of /dev/pts/N.
func minor(dev int) int { return dev&0xff | dev>>12&0xfff00 }

func busyExec(all []process, self int, idle func(tty int) time.Duration, quiet time.Duration) string {
	byID, children := map[int]process{}, map[int][]process{}
	for _, p := range all {
		byID[p.pid] = p
		if p.state != 'Z' {
			children[p.parent] = append(children[p.parent], p)
		}
	}
	mine := self
	for byID[mine].parent != 0 {
		if _, ok := byID[byID[mine].parent]; !ok {
			break
		}
		mine = byID[mine].parent
	}
	for _, p := range children[0] {
		if p.pid == mine || slices.Contains(p.args, "_project") {
			continue
		}
		command := p
		if p.runAs() {
			// The wrapper, until it has started what it wraps.
			if inner := children[p.pid]; len(inner) > 0 {
				command = inner[0]
			}
		}
		name := "a command"
		if len(command.args) > 0 {
			name = filepath.Base(command.args[0])
		}
		switch {
		case p.tty == 0:
			return fmt.Sprintf("%s is running (pid %d)", name, command.pid)
		case len(children[command.pid]) > 0:
			return fmt.Sprintf("a command is running in a terminal (pid %d)", children[command.pid][0].pid)
		case idle(p.tty) < quiet:
			return fmt.Sprintf("a terminal is in use (pid %d)", command.pid)
		}
	}
	return ""
}

// hangup sends the processes on one terminal what the kernel would if the
// terminal were theirs to lose.
func hangup(args []string) error {
	if len(args) != 1 || args[0] == "" {
		return fmt.Errorf("usage: _kube-hangup ID")
	}
	all, err := processes("/proc")
	if err != nil {
		return err
	}
	for _, pid := range onTerminal(all, args[0]) {
		_ = syscall.Kill(pid, syscall.SIGHUP)
	}
	return nil
}

func onTerminal(all []process, id string) []int {
	tty := 0
	for _, p := range all {
		if p.runAs() && slices.Contains(p.args, ExecIDVar+"="+id) {
			tty = p.tty
		}
	}
	if tty == 0 {
		return nil
	}
	var out []int
	for _, p := range all {
		if p.tty == tty {
			out = append(out, p.pid)
		}
	}
	return out
}
