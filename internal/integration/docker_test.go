package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/cxzupdate"
)

// An engine is a Docker for one installation, whose containers are processes of
// this host: its Manager, whichever build an image of it has, and the helper
// that replaces it. Its projects run nothing and only say whether they are idle.
// Nothing here reaches the Docker of the host.
type engine struct {
	t     *testing.T
	dir   string // what the engine keeps
	state string // the Manager's state directory
	owner string
	env   []string

	mu     sync.Mutex
	images map[string]string // image -> executable, "" for one that does not start
	boxes  map[string]*box
	made   int
	// said is every command that was run.
	said []string
	busy bool
}

type mount struct {
	Source, Destination, Type, Name string
	RW                              bool
}

type box struct {
	ID     string `json:"Id"`
	Name   string
	Config struct {
		Image  string
		Labels map[string]string
		Env    []string
	}
	State struct {
		Running bool
		Status  string
	}
	Mounts     []mount
	HostConfig map[string]any

	process *exec.Cmd
	exited  chan struct{}
}

const shimEnv = "CXZ_TEST_DOCKER_SHIM"

type shimAnswer struct {
	Out, Err string
}

// dockerShim is the docker command that the binaries under test find. The engine
// is in the test's own process.
func dockerShim(args []string) {
	socket := strings.TrimPrefix(os.Getenv("DOCKER_HOST"), "unix://")
	client := http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}}
	body, _ := json.Marshal(args)
	var answer shimAnswer
	res, err := client.Post("http://docker/shim", "application/json", bytes.NewReader(body))
	if err == nil {
		err = json.NewDecoder(res.Body).Decode(&answer)
	}
	if err != nil {
		answer.Err = err.Error()
	}
	fmt.Print(answer.Out)
	if answer.Err != "" {
		fmt.Fprintln(os.Stderr, answer.Err)
		os.Exit(1)
	}
	os.Exit(0)
}

// newEngine has a running Manager of the build that image has.
func newEngine(t *testing.T, dir, image string, images map[string]string, env ...string) *engine {
	t.Helper()
	e := &engine{t: t, dir: dir, state: filepath.Join(dir, "state"), owner: core.ID(), images: images, boxes: map[string]*box{}}
	bin := filepath.Join(dir, "bin")
	for _, d := range []string{bin, e.state} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\n"+shimEnv+"=1 exec '"+exe+"' \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "docker.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	s := &http.Server{Handler: e}
	go s.Serve(l)
	t.Cleanup(func() { s.Close() })
	e.env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "DOCKER_HOST=unix://"+socket, "CXZ_PROJECT_ID=")
	e.env = append(e.env, env...)

	m := &box{ID: "manager-0", Name: "/manager", HostConfig: map[string]any{}}
	m.Config.Image = image
	m.Config.Labels = map[string]string{"cxz.owner": e.owner, "cxz.role": "daemon"}
	m.Config.Env = []string{"CXZ_OWNER=" + e.owner, "CXZ_MANAGER_CONTAINER=manager", "CXZ_MANAGER_IMAGE=" + image}
	m.Mounts = []mount{{Type: "volume", Name: "state", Destination: e.state, RW: true}}
	e.boxes[m.ID] = m
	e.mu.Lock()
	defer e.mu.Unlock()
	if err = e.start(m); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		for _, b := range e.boxes {
			e.stop(b, syscall.SIGKILL)
		}
	})
	return e
}

func (e *engine) command(executable string, env []string, args ...string) *exec.Cmd {
	c := exec.Command(executable, args...)
	c.Dir = e.dir
	c.Env = append(slices.Clone(e.env), env...)
	log, err := os.OpenFile(filepath.Join(e.dir, "log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err == nil {
		c.Stdout, c.Stderr = log, log
	}
	return c
}

func (e *engine) start(b *box) error {
	if b.State.Running {
		return nil
	}
	executable := e.images[b.Config.Image]
	if executable == "" {
		return fmt.Errorf("open %s/overlay2/merged: exec format error", e.dir)
	}
	if b.Config.Labels["cxz.role"] == "daemon" {
		c := e.command(executable, b.Config.Env, "--state", e.state, "manager", "serve")
		if err := c.Start(); err != nil {
			return err
		}
		exited := make(chan struct{})
		b.process, b.exited = c, exited
		go func() { _ = c.Wait(); close(exited) }()
	}
	b.State.Running = true
	return nil
}

func (e *engine) stop(b *box, with syscall.Signal) {
	if b.process != nil {
		_ = b.process.Process.Signal(with)
		select {
		case <-b.exited:
		case <-time.After(20 * time.Second):
			_ = b.process.Process.Kill()
			<-b.exited
		}
		b.process = nil
	}
	b.State.Running = false
}

func (e *engine) find(name string) (*box, error) {
	for _, b := range e.boxes {
		if b.ID == name || b.Name == "/"+name {
			return b, nil
		}
	}
	return nil, fmt.Errorf("Error: No such object: %s", name)
}

// restart is a Manager that dies and that Docker starts again.
func (e *engine) restart() {
	e.t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	b, err := e.find("manager")
	if err != nil {
		e.t.Fatal(err)
	}
	e.stop(b, syscall.SIGKILL)
	if err = e.start(b); err != nil {
		e.t.Fatal(err)
	}
}

// ran counts the commands that begin with this.
func (e *engine) ran(prefix string) (n int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, v := range e.said {
		if strings.HasPrefix(v, prefix) {
			n++
		}
	}
	return n
}

func (e *engine) log() string {
	b, _ := os.ReadFile(filepath.Join(e.dir, "log"))
	return string(b[max(0, len(b)-6000):])
}

// project adds a project whose one session is in a turn, or not.
func (e *engine) project(busy bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	b := &box{ID: "project-0", Name: "/project"}
	b.Config.Labels = map[string]string{"cxz.owner": e.owner, "cxz.project": "secret-project"}
	b.Mounts = []mount{{Type: "volume", Name: "project-state", Destination: "/cxz/state", RW: true}}
	b.State.Running = true
	e.boxes[b.ID], e.busy = b, busy
}

func (e *engine) idle() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.busy = false
}

func (e *engine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	reply := func(v any, err error) {
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(v)
	}
	if r.URL.Path == "/shim" {
		var args []string
		_ = json.NewDecoder(r.Body).Decode(&args)
		e.said = append(e.said, strings.Join(args, " "))
		out, err := e.run(args)
		answer := shimAnswer{Out: out}
		if err != nil {
			answer.Err = err.Error()
		}
		reply(answer, nil)
		return
	}
	// The API is asked only to clone the Manager's container.
	if path := r.URL.Path[strings.Index(r.URL.Path, "/containers/"):]; r.Method == http.MethodGet {
		reply(e.find(strings.TrimSuffix(strings.TrimPrefix(path, "/containers/"), "/json")))
		return
	}
	e.made++
	b := &box{ID: fmt.Sprintf("manager-%d", e.made), Name: "/" + r.URL.Query().Get("name")}
	data, _ := io.ReadAll(r.Body)
	if err := json.Unmarshal(data, &b.Config); err != nil {
		reply(nil, err)
		return
	}
	b.Mounts = []mount{{Type: "volume", Name: "state", Destination: e.state, RW: true}}
	e.boxes[b.ID] = b
	reply(map[string]string{"Id": b.ID}, nil)
}

func (e *engine) run(args []string) (string, error) {
	if len(args) == 0 {
		return "", fmt.Errorf("nothing asked")
	}
	last := args[len(args)-1]
	switch args[0] {
	case "inspect":
		b, err := e.find(last)
		if err != nil {
			return "", err
		}
		out, err := json.Marshal([]*box{b})
		return string(out), err
	case "ps":
		var ids []string
		for id := range e.boxes {
			ids = append(ids, id)
		}
		return strings.Join(ids, "\n"), nil
	case "pull":
		return "", nil
	case "rename":
		b, err := e.find(args[1])
		if err == nil {
			b.Name = "/" + last
		}
		return "", err
	case "stop":
		b, err := e.find(last)
		if err == nil {
			e.stop(b, syscall.SIGTERM)
		}
		return "", err
	case "start":
		b, err := e.find(last)
		if err != nil {
			return "", err
		}
		return "", e.start(b)
	case "rm":
		b, err := e.find(last)
		if err == nil {
			e.stop(b, syscall.SIGKILL)
			delete(e.boxes, b.ID)
		}
		return "", err
	case "run":
		return "", e.help(args[1:])
	case "exec":
		args = args[1:]
		if args[0] == "--user" {
			args = args[2:]
		}
		b, err := e.find(args[0])
		if err != nil {
			return "", err
		}
		return e.inside(b, args[1:])
	}
	return "", fmt.Errorf("this engine does not do %q", args[0])
}

func (e *engine) inside(b *box, args []string) (string, error) {
	if b.Config.Labels["cxz.project"] == "" {
		if slices.Equal(args[1:], []string{"_publish-tools"}) {
			return "", nil
		}
		return "", fmt.Errorf("this engine does not run %q", args)
	}
	if args[0] == "stat" {
		return "1000\n", nil
	}
	if len(args) < 4 || args[1] != "_maintenance" {
		return "", fmt.Errorf("this engine does not run %q", args)
	}
	h := cxzupdate.Health{Ready: true, Sessions: map[string]string{"session": "run"}}
	h.Build.Protocol, h.Build.Schema = cxzupdate.Protocol, cxzupdate.Schema
	if e.busy {
		if args[3] == "prepare" {
			return "", fmt.Errorf("session 4d683e9c in /home/somebody/secret: agent not idle")
		}
		h.Ready, h.Reason = false, "session 4d683e9c: agent not idle"
	}
	out, err := json.Marshal(h)
	return string(out), err
}

// help runs the container that replaces the Manager, with the retries that it is
// started with.
func (e *engine) help(args []string) error {
	at := slices.Index(args, "_update-manager")
	name := slices.Index(args, "--name")
	if at < 1 || name < 0 {
		return fmt.Errorf("this engine does not run %q", args)
	}
	executable := e.images[args[at-1]]
	b := &box{ID: args[name+1], Name: "/" + args[name+1]}
	b.Config.Labels = map[string]string{"cxz.owner": e.owner, "cxz.role": "update"}
	b.State.Running = true
	e.boxes[b.ID] = b
	go func() {
		for range 4 {
			if e.command(executable, nil, args[at:]...).Run() == nil {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		b.State.Running = false
	}()
	return nil
}
