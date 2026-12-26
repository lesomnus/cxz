package workspace

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/tailscale/hujson"
)

// access is one thing a project's configuration asks for that is not its
// container's own: a path of the host, a privilege, or something that cxz
// cannot read and so cannot tell.
type access struct {
	// at is where it is asked for, as a JSON Pointer.
	at string
	// what is said to a person. A value from the configuration is in it only
	// where the answer depends on it, such as a path, and always quoted: a
	// project must not be able to write lines of its own into the question.
	what string
	// value is the whole of what was asked, for the digest of an answer.
	value any
	// known is what [Findings] says about the same, if it says anything. It is
	// not said twice, and an answer already given to it stands.
	known string
}

// reach judges one project's configuration. It names no more than it has seen:
// see docs/security.md for what stays out of its sight.
type reach struct {
	workspace string
	// roots are the directories whose content is the project's own: the
	// workspace and, for a template, where cxz wrote it.
	roots []string
	env   func(string) (string, bool)
	// volumes are names, or the beginnings of names that end in a hyphen, of
	// the volumes this installation keeps its own data in.
	volumes []string
	found   []access
}

const (
	knownSocket  = "Docker socket"
	knownPrivate = "privileged container"
	knownNetwork = "host network"
	knownPID     = "host PID"
	knownAdmin   = "SYS_ADMIN"
)

func (r *reach) add(at, what string, value any) { r.know(at, what, value, "") }

func (r *reach) know(at, what string, value any, known string) {
	r.found = append(r.found, access{at: at, what: what, value: value, known: known})
}

// unclear is for what may give access and cannot be read. Saying nothing about
// it would say that there is nothing.
func (r *reach) unclear(at, what string, value any) {
	r.add(at, "cannot tell what this gives access to: "+quote(what), value)
}

// quote keeps a value on its own line and short.
func quote(s string) string {
	if v := []rune(s); len(v) > 200 {
		s = string(v[:200]) + "…"
	}
	return strconv.Quote(s)
}

func pointer(at string, keys ...string) string {
	for _, key := range keys {
		at += "/" + strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
	}
	return at
}

func item(at string, i int) string { return at + "/" + strconv.Itoa(i) }

// followed is where a path leads, with every symbolic link in it resolved as
// far as it exists. What does not exist is taken by its name: the manager does
// not see the host outside the workspaces, and Docker makes missing directories.
func followed(name string) string {
	rest := strings.Split(filepath.ToSlash(name), "/")
	at := "/"
	for links := 0; len(rest) > 0; {
		part := rest[0]
		rest = rest[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			at = path.Dir(at)
			continue
		}
		next := path.Join(at, part)
		target, err := os.Readlink(next)
		if err != nil {
			at = next
			continue
		}
		if links++; links > 255 {
			return "/" // It leads nowhere, and is not inside anything.
		}
		if strings.HasPrefix(target, "/") {
			at = "/"
		}
		rest = append(strings.Split(target, "/"), rest...)
	}
	return at
}

func within(root, name string) bool {
	return name == root || strings.HasPrefix(name, strings.TrimSuffix(root, "/")+"/")
}

// outside is where an absolute path leads if that is not inside the project.
// `..` after a link means one thing to who cleans the path first and another to
// the kernel, so both have to stay inside.
func (r *reach) outside(name string) (string, bool) {
	for _, v := range []string{followed(path.Clean(name)), followed(name)} {
		if !slices.ContainsFunc(r.roots, func(root string) bool { return within(followed(root), v) }) {
			return v, true
		}
	}
	return "", false
}

// hostPath judges a path that is given to the container or read for it.
func (r *reach) hostPath(at, does, name string, value any) {
	switch {
	case strings.Contains(name, "${") || !strings.HasPrefix(name, "/"):
		r.unclear(at, name, value)
	default:
		if where, out := r.outside(name); out {
			known := ""
			if path.Base(where) == "docker.sock" {
				known = knownSocket
			}
			r.know(at, does+": "+quote(where), []any{value, where}, known)
		}
	}
}

const (
	doesMount = "mounts a host path outside the workspace"
	doesRead  = "reads a file outside the workspace"
	doesBuild = "builds from a path outside the workspace"
	doesWrite = "writes a file outside the workspace"
)

// volume judges a named volume. Most are the project's or a cache; the
// installation's hold every project's conversations, its logins and its keys.
func (r *reach) volume(at, name string, value any) {
	for _, v := range r.volumes {
		if name == v || strings.HasSuffix(v, "-") && strings.HasPrefix(name, v) {
			r.add(at, "mounts a volume of the cxz installation: "+quote(name), value)
			return
		}
	}
	if strings.Contains(name, "${") {
		r.unclear(at, name, value)
	}
}

// source judges what is mounted by how it is written: a path is the host's
// whatever type is said to be, as the CLI turns some of these into Compose's
// short form, where the path alone decides.
func (r *reach) source(at, kind, source string, value any) {
	switch {
	case kind == "tmpfs" || kind == "image" && !pathLike(source):
	case source == "" && (kind == "volume" || kind == ""):
	case kind == "bind" || pathLike(source):
		r.hostPath(at, doesMount, source, value)
	case kind == "volume" || kind == "":
		r.volume(at, source, value)
	default:
		r.unclear(at, kind, value)
	}
}

func pathLike(s string) bool { return s != "" && strings.ContainsAny(s[:1], `/.~\`) }

// localDriver judges the options of Docker's local volume driver, which are
// mount(8)'s: a volume can be a path of the host by another name.
func (r *reach) localDriver(at, driver string, options map[string]string, value any) {
	if driver != "" && driver != "local" {
		r.unclear(at, driver, value)
		return
	}
	device, kind := options["device"], options["type"]
	if device == "" {
		return
	}
	network := kind == "nfs" || kind == "nfs4" || kind == "cifs" || kind == "tmpfs"
	for _, o := range strings.Split(options["o"], ",") {
		if o = strings.TrimSpace(o); strings.Contains(o, "bind") || o == "move" || o == "remount" {
			network = false
		}
	}
	if network {
		return
	}
	// A project can itself be under /dev, as in /dev/shm, and its own files are
	// not a device for that.
	if _, out := r.outside(device); out && strings.HasPrefix(device, "/dev/") {
		r.add(at, "gives access to a device of the host: "+quote(device), value)
		return
	}
	r.hostPath(at, doesMount, device, value)
}

// mount judges a `--mount` value, which is one line of CSV.
func (r *reach) mount(at, text string) {
	fields, err := csv.NewReader(strings.NewReader(text)).Read()
	if err != nil {
		r.unclear(at, text, text)
		return
	}
	kind, driver, options := "", "", map[string]string{}
	var sources []string
	for _, field := range fields {
		key, value, _ := strings.Cut(field, "=")
		value = strings.TrimSpace(value)
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "type":
			kind = strings.ToLower(value)
		case "source", "src":
			sources = append(sources, value)
		case "volume-driver":
			driver = value
		case "volume-opt":
			name, v, _ := strings.Cut(value, "=")
			options[name] = v
		case "target", "dst", "destination", "readonly", "ro", "consistency", "bind-propagation", "bind-nonrecursive", "bind-recursive",
			"bind-create-src", "volume-nocopy", "volume-label", "volume-subpath", "image-subpath", "tmpfs-size", "tmpfs-mode", "external", "rw", "":
		default:
			r.unclear(at, key, text)
		}
	}
	// The last one of several counts for Docker; what counts for the CLI is not
	// worth depending on.
	for _, v := range sources {
		r.source(at, kind, v, text)
	}
	if len(sources) == 0 && kind == "bind" {
		r.unclear(at, text, text)
	}
	r.localDriver(at, driver, options, text)
}

func (r *reach) mountValue(at string, v any) {
	switch x := v.(type) {
	case string:
		r.mount(at, x)
	case map[string]any:
		kind, _ := x["type"].(string)
		source, ok := x["source"].(string)
		if !ok && x["source"] != nil {
			r.unclear(at, "source", v)
			return
		}
		if !ok && kind == "bind" {
			r.unclear(at, "source", v)
			return
		}
		// It is put into a `--mount` as it is, so a comma in it is one there.
		if strings.ContainsAny(kind+source+text(x["target"]), ",\"\n") {
			r.unclear(at, source, v)
			return
		}
		r.source(at, strings.ToLower(kind), source, v)
	case nil:
	default:
		r.unclear(at, fmt.Sprint(v), v)
	}
}

func text(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// shortVolume judges a `-v` value.
func (r *reach) shortVolume(at, value string) {
	source, _, ok := strings.Cut(value, ":")
	if ok {
		r.source(at, "", source, value)
	}
}

// defaultCapabilities are Docker's for every container.
var defaultCapabilities = strings.Fields("AUDIT_WRITE CHOWN DAC_OVERRIDE FOWNER FSETID KILL MKNOD NET_BIND_SERVICE NET_RAW SETFCAP SETGID SETPCAP SETUID SYS_CHROOT")

func (r *reach) capability(at string, v any) {
	name, ok := v.(string)
	if !ok {
		r.unclear(at, "capabilities", v)
		return
	}
	short := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(name)), "CAP_")
	if slices.Contains(defaultCapabilities, short) {
		return
	}
	known := ""
	if strings.Contains(name, knownAdmin) {
		known = knownAdmin
	}
	r.know(at, "adds capabilities: "+quote(name), v, known)
}

func (r *reach) securityOption(at string, v any) {
	name, ok := v.(string)
	if !ok {
		r.unclear(at, "security options", v)
		return
	}
	switch strings.ReplaceAll(name, ":", "=") {
	case "no-new-privileges", "no-new-privileges=true":
		return
	}
	r.add(at, "changes the confinement of the container: "+quote(name), v)
}

// namespace judges whose namespace of a kind the container is put in.
func (r *reach) namespace(at, kind, of, known string) {
	switch {
	case of == "host":
		r.know(at, "shares a namespace with the host: "+kind, of, known)
	case strings.HasPrefix(of, "container:"):
		r.add(at, "joins the "+kind+" namespace of another container: "+quote(strings.TrimPrefix(of, "container:")), of)
	case strings.Contains(of, "${"):
		r.unclear(at, kind, of)
	}
}

func (r *reach) device(at string, v any) {
	name, _ := v.(string)
	if m, ok := v.(map[string]any); ok {
		if name, _ = m["source"].(string); name == "" {
			name = text(m["driver"])
		}
	}
	if name == "" {
		r.add(at, "gives access to devices of the host", v)
		return
	}
	r.add(at, "gives access to a device of the host: "+quote(name), v)
}

// each calls f for every item of a list, or for the one value that is none.
func each(at string, v any, f func(string, any)) {
	switch x := v.(type) {
	case nil:
	case []any:
		for i, e := range x {
			f(item(at, i), e)
		}
	default:
		f(at, x)
	}
}

// What follows is `docker run`'s and `docker build`'s flags, by what they mean
// here. A flag that is in neither is one that this cannot judge.

type flagKind struct {
	// value is whether it takes one.
	value bool
	judge func(r *reach, at, value string)
}

var shortFlags = map[byte]string{'a': "attach", 'c': "cpu-shares", 'd': "detach", 'e': "env", 'h': "hostname", 'i': "interactive", 'l': "label", 'm': "memory",
	'p': "publish", 'P': "publish-all", 'q': "quiet", 't': "tty", 'u': "user", 'v': "volume", 'w': "workdir"}

var runFlags = flagTable(
	"detach disable-content-trust help init interactive no-healthcheck oom-kill-disable publish-all quiet read-only rm sig-proxy tty",
	"add-host attach blkio-weight blkio-weight-device cap-drop cpu-count cpu-percent cpu-period cpu-quota cpu-rt-period cpu-rt-runtime cpu-shares cpus cpuset-cpus cpuset-mems "+
		"detach-keys device-read-bps device-read-iops device-write-bps device-write-iops dns dns-opt dns-option dns-search domainname entrypoint env expose group-add "+
		"health-cmd health-interval health-retries health-start-interval health-start-period health-timeout hostname ip ip6 isolation kernel-memory label link link-local-ip "+
		"log-driver log-opt mac-address memory memory-reservation memory-swap memory-swappiness name net-alias network-alias oom-score-adj pids-limit platform publish pull restart "+
		"shm-size stop-signal stop-timeout storage-opt sysctl tmpfs ulimit user workdir",
	map[string]flagKind{
		"volume":       {true, (*reach).shortVolume},
		"mount":        {true, (*reach).mount},
		"volumes-from": {true, func(r *reach, at, v string) { r.add(at, "mounts the volumes of another container: "+quote(v), v) }},
		"privileged": {false, func(r *reach, at, v string) {
			if on, err := strconv.ParseBool(v); err != nil || on {
				r.know(at, "asks for a privileged container", v, knownPrivate)
			}
		}},
		"use-api-socket":     {false, func(r *reach, at, v string) { r.add(at, "gives access to the host's Docker", v) }},
		"cap-add":            {true, func(r *reach, at, v string) { r.capability(at, v) }},
		"security-opt":       {true, func(r *reach, at, v string) { r.securityOption(at, v) }},
		"device":             {true, func(r *reach, at, v string) { r.device(at, v) }},
		"device-cgroup-rule": {true, func(r *reach, at, v string) { r.device(at, v) }},
		"gpus":               {true, func(r *reach, at, v string) { r.device(at, "gpu") }},
		"pid":                {true, func(r *reach, at, v string) { r.namespace(at, "PID", v, knownPID) }},
		"ipc":                {true, func(r *reach, at, v string) { r.namespace(at, "IPC", v, "") }},
		"uts":                {true, func(r *reach, at, v string) { r.namespace(at, "UTS", v, "") }},
		"userns":             {true, func(r *reach, at, v string) { r.namespace(at, "user", v, "") }},
		"cgroupns":           {true, func(r *reach, at, v string) { r.namespace(at, "cgroup", v, "") }},
		"cgroup-parent":      {true, func(r *reach, at, v string) { r.add(at, "runs in a cgroup of its choice: "+quote(v), v) }},
		"network":            {true, (*reach).network},
		"net":                {true, (*reach).network},
		"env-file":           {true, func(r *reach, at, v string) { r.hostPath(at, doesRead, v, v) }},
		"label-file":         {true, func(r *reach, at, v string) { r.hostPath(at, doesRead, v, v) }},
		"cidfile":            {true, func(r *reach, at, v string) { r.hostPath(at, doesWrite, v, v) }},
	})

var buildFlags = flagTable(
	"no-cache pull quiet compress force-rm rm",
	"add-host build-arg label memory memory-swap no-cache-filter platform progress shm-size tag target ulimit cpu-period cpu-quota cpu-shares cpuset-cpus cpuset-mems",
	map[string]flagKind{
		"network":       {true, (*reach).network},
		"cache-from":    {true, func(r *reach, at, v string) { r.buildCache(at, doesRead, v) }},
		"cache-to":      {true, func(r *reach, at, v string) { r.buildCache(at, doesWrite, v) }},
		"build-context": {true, func(r *reach, at, v string) { _, p, _ := strings.Cut(v, "="); r.buildContext(at, p, v) }},
	})

func flagTable(switches, values string, judged map[string]flagKind) map[string]flagKind {
	for _, v := range strings.Fields(switches) {
		judged[v] = flagKind{}
	}
	for _, v := range strings.Fields(values) {
		judged[v] = flagKind{value: true}
	}
	return judged
}

func (r *reach) network(at, value string) {
	// The long form is `name=NETWORK,alias=…`.
	for _, v := range strings.Split(value, ",") {
		r.namespace(at, "network", strings.TrimPrefix(v, "name="), knownNetwork)
	}
}

func (r *reach) buildCache(at, does, value string) {
	if !strings.Contains(value, "=") {
		return // The name of an image.
	}
	for _, v := range strings.Split(value, ",") {
		if name, dir, _ := strings.Cut(v, "="); name == "src" || name == "dest" {
			r.hostPath(at, does, dir, value)
		}
	}
}

func (r *reach) buildContext(at, value string, whole any) {
	if strings.Contains(value, "://") || strings.HasPrefix(value, "service:") || strings.HasPrefix(value, "target:") || strings.HasPrefix(value, "git@") {
		return
	}
	r.hostPath(at, doesBuild, value, whole)
}

// buildKeys judges the SSH keys a build may use: `default`, for the agent there
// is, or `ID=PATH,…`.
func (r *reach) buildKeys(at, value string) {
	if _, paths, ok := strings.Cut(value, "="); ok {
		for _, v := range strings.Split(paths, ",") {
			r.hostPath(at, doesRead, v, value)
		}
	}
}

func (r *reach) from(base, name string) string {
	if filepath.IsAbs(name) {
		return name
	}
	return base + "/" + name
}

// ignoreFiles judges what is read beside a build without being named.
func (r *reach) ignoreFiles(at, context, dockerfile string) {
	for _, name := range []string{context + "/.dockerignore", dockerfile + ".dockerignore"} {
		if _, err := os.Lstat(name); err == nil {
			r.hostPath(at, doesRead, name, name)
		}
	}
}

// flags reads arguments as Docker's command line does, so that the value of one
// flag is not taken for another one.
func (r *reach) flags(at string, v any, table map[string]flagKind) {
	list, ok := v.([]any)
	if !ok {
		if v != nil {
			r.unclear(at, "arguments that are no list", v)
		}
		return
	}
	args := make([]string, len(list))
	for i := range list {
		if args[i], ok = list[i].(string); !ok {
			r.unclear(item(at, i), fmt.Sprint(list[i]), list[i])
			return
		}
	}
	for i := 0; i < len(args); i++ {
		here, arg := item(at, i), args[i]
		take := func(rest string, attached bool) (string, bool) {
			if attached {
				return rest, true
			}
			if i+1 >= len(args) {
				return "", false
			}
			i++
			return args[i], true
		}
		use := func(kind flagKind, name, value string, ok bool) {
			switch {
			case !ok:
				// It takes the argument that the CLI puts after these.
				r.unclear(here, name, args)
			case kind.judge != nil && strings.Contains(value, "${"):
				r.unclear(here, name, value)
			case kind.judge != nil:
				kind.judge(r, here, value)
			}
		}
		if name, long := strings.CutPrefix(arg, "--"); long && name != "" {
			name, value, attached := strings.Cut(name, "=")
			kind, known := table[name]
			switch {
			case !known:
				r.unclear(here, "--"+name, args)
				if !attached && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
					i++ // Perhaps its value, and part of what cannot be told.
				}
			case kind.value:
				value, ok := take(value, attached)
				use(kind, "--"+name, value, ok)
			default:
				if !attached {
					value = "true"
				}
				use(kind, "--"+name, value, true)
			}
			continue
		}
		if len(arg) < 2 || arg[0] != '-' || arg == "--" {
			// Docker takes it for the image, and what follows for a command.
			r.unclear(here, arg, args)
			return
		}
		for rest := arg[1:]; rest != ""; {
			name := shortFlags[rest[0]]
			kind, known := table[name]
			if !known {
				r.unclear(here, "-"+rest[:1], args)
				break
			}
			rest = rest[1:]
			if kind.value {
				value, ok := take(strings.TrimPrefix(rest, "="), rest != "")
				use(kind, "--"+name, value, ok)
				break
			}
			if strings.HasPrefix(rest, "=") {
				break
			}
		}
	}
}

var variables = regexp.MustCompile(`\$\{([^}]*)\}`)

// substituted is a configuration with the variables that the Dev Container CLI
// replaces. One that has no value before there is a container stays as it is,
// which is what makes it unclear where it matters.
func (r *reach) substituted(v any) any {
	switch x := v.(type) {
	case string:
		return variables.ReplaceAllStringFunc(x, func(s string) string {
			kind, rest, _ := strings.Cut(s[2:len(s)-1], ":")
			switch kind {
			case "localWorkspaceFolder":
				return r.workspace
			case "localWorkspaceFolderBasename":
				return filepath.Base(r.workspace)
			case "devcontainerId":
				return "devcontainer" // A hash: letters and digits.
			case "env", "localEnv":
				name, otherwise, _ := strings.Cut(rest, ":")
				if value, ok := r.env(name); ok {
					return value
				}
				return otherwise
			}
			return s
		})
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = r.substituted(x[i])
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k := range x {
			out[k] = r.substituted(x[k])
		}
		return out
	}
	return v
}

// devcontainer judges a devcontainer.json. base is the directory it is in.
func (r *reach) devcontainer(raw map[string]any, base string) {
	cfg, _ := r.substituted(raw).(map[string]any)
	r.properties("", cfg)
	r.hostCommand("/initializeCommand", cfg["initializeCommand"], base)
	if v, ok := cfg["workspaceMount"]; ok {
		r.mountValue("/workspaceMount", v)
	}
	r.flags("/runArgs", cfg["runArgs"], runFlags)
	if v := text(cfg["image"]); strings.HasPrefix(v, "-") {
		r.unclear("/image", v, v)
	}
	if v, ok := cfg["dockerComposeFile"].([]any); ok && len(v) == 0 {
		r.unclear("/dockerComposeFile", "Compose files that are not named", v)
	}
	relative := func(at string, v any) {
		name, ok := v.(string)
		if !ok {
			if v != nil {
				r.unclear(at, fmt.Sprint(v), v)
			}
			return
		}
		if !filepath.IsAbs(name) {
			name = base + "/" + name
		}
		r.hostPath(at, doesBuild, name, v)
	}
	relative("/dockerFile", cfg["dockerFile"])
	relative("/context", cfg["context"])
	if name := text(cfg["dockerFile"]); name != "" {
		r.ignoreFiles("/dockerFile", r.from(base, text(cfg["context"])), r.from(base, name))
	}
	if build, ok := cfg["build"].(map[string]any); ok {
		relative("/build/dockerfile", build["dockerfile"])
		relative("/build/context", build["context"])
		r.ignoreFiles("/build", r.from(base, text(build["context"])), r.from(base, text(build["dockerfile"])))
		r.flags("/build/options", build["options"], buildFlags)
		each("/build/cacheFrom", build["cacheFrom"], func(at string, v any) { r.buildCache(at, doesRead, text(v)) })
	}
	if v, ok := cfg["hostRequirements"].(map[string]any); ok && v["gpu"] != nil && v["gpu"] != false {
		r.device("/hostRequirements/gpu", "gpu")
	}
	r.features("/features", cfg["features"], base, map[string]bool{})
}

// properties are those that a devcontainer.json and a feature share.
func (r *reach) properties(at string, cfg map[string]any) {
	if v, ok := cfg["privileged"]; ok && v != nil && v != false {
		r.know(pointer(at, "privileged"), "asks for a privileged container", v, knownPrivate)
	}
	each(pointer(at, "capAdd"), cfg["capAdd"], r.capability)
	each(pointer(at, "securityOpt"), cfg["securityOpt"], r.securityOption)
	each(pointer(at, "mounts"), cfg["mounts"], r.mountValue)
}

// features judges the features a configuration names. One of the project's own
// is read; for any other, somebody else says what it asks for and may say
// something else tomorrow.
func (r *reach) features(at string, v any, base string, seen map[string]bool) {
	all, ok := v.(map[string]any)
	if !ok {
		if v != nil {
			r.unclear(at, "features", v)
		}
		return
	}
	names := make([]string, 0, len(all))
	for name := range all {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		here := pointer(at, name)
		if !strings.HasPrefix(name, "./") && !strings.HasPrefix(name, "../") {
			r.add(here, "installs a feature that cxz has not read, which may ask for mounts and privileges: "+quote(name), name)
			continue
		}
		dir := filepath.Join(base, name)
		if seen[dir] {
			continue
		}
		seen[dir] = true
		// The CLI copies the directory to where the image is built. Links in it
		// stay links, and so lead nowhere there.
		file := filepath.Join(dir, "devcontainer-feature.json")
		read := func(name string) ([]byte, error) { return readProjectFile(r.workspace, name) }
		if where, out := r.outside(file); out {
			r.add(here, doesRead+": "+quote(where), []any{name, where})
			read = os.ReadFile
		}
		b, err := read(file)
		if err == nil {
			b, err = hujson.Standardize(b)
		}
		var feature map[string]any
		if err != nil || json.Unmarshal(b, &feature) != nil {
			r.unclear(here, name, name)
			continue
		}
		feature, _ = r.substituted(feature).(map[string]any)
		r.properties(here, feature)
		r.features(pointer(here, "dependsOn"), feature["dependsOn"], base, seen)
	}
}
