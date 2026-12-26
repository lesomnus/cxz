package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/compose-spec/compose-go/v2/dotenv"
	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"
)

// composeModel is a project's Compose files as Compose resolves them: merged,
// with what they include and extend, their variables, and absolute paths. Read
// one by one they do not say what they do.
func composeModel(ctx context.Context, files []string, project string, environ []string) (map[string]any, error) {
	dir := filepath.Dir(files[0])
	env := types.NewMapping(environ)
	env["COMPOSE_PROJECT_NAME"] = project
	values, err := dotenv.GetEnvFromFile(env, []string{filepath.Join(dir, ".env")})
	if err == nil {
		env = env.Merge(values)
	} else if _, stat := os.Stat(filepath.Join(dir, ".env")); !errors.Is(stat, fs.ErrNotExist) {
		return nil, err
	}
	details := types.ConfigDetails{WorkingDir: dir, Environment: env}
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		details.ConfigFiles = append(details.ConfigFiles, types.ConfigFile{Filename: file, Content: b})
	}
	return loader.LoadModelWithContext(ctx, details, func(o *loader.Options) {
		o.SkipNormalization = true
		o.SkipConsistencyCheck = true
		o.SkipDefaultValues = true
		o.SkipResolveEnvironment = true
		o.SkipResolveLabels = true
		o.ResolvePaths = true
		o.SetProjectName(project, true)
	})
}

// composeHarmless are the keys of a service that ask for nothing of the host.
// A key in neither this nor [reach.service] is one that is newer than this.
var composeHarmless = keySet("annotations attach blkio_config cap_drop command configs container_name cpu_count cpu_percent cpu_period cpu_quota cpu_rt_period cpu_rt_runtime " +
	"cpu_shares cpus cpuset depends_on develop dns dns_opt dns_search domainname entrypoint environment expose extends external_links extra_hosts group_add healthcheck hostname " +
	"image init isolation labels links logging mac_address mem_limit mem_reservation mem_swappiness memswap_limit models networks oom_kill_disable oom_score_adj pids_limit platform " +
	"ports profiles pull_policy pull_refresh_after read_only restart scale secrets shm_size stdin_open stop_grace_period stop_signal storage_opt sysctls tmpfs tty ulimits user working_dir")

var composeBuildHarmless = keySet("args dockerfile_inline extra_hosts isolation labels no_cache no_cache_filter platforms provenance pull sbom secrets shm_size tags target ulimits")

func keySet(s string) map[string]bool {
	out := map[string]bool{}
	for _, v := range strings.Fields(s) {
		out[v] = true
	}
	return out
}

func sorted(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// compose judges a resolved Compose model.
func (r *reach) compose(model map[string]any) {
	for _, section := range sorted(model) {
		at := pointer("", section)
		items, _ := model[section].(map[string]any)
		switch section {
		case "services":
			for _, name := range sorted(items) {
				if v, ok := items[name].(map[string]any); ok {
					r.service(pointer(at, name), v)
				}
			}
		case "volumes":
			for _, name := range sorted(items) {
				v, ok := items[name].(map[string]any)
				if !ok {
					continue
				}
				here := pointer(at, name)
				if called := text(v["name"]); called != "" {
					r.volume(here, called, v)
				} else if v["external"] == true {
					r.volume(here, name, v)
				}
				options := map[string]string{}
				if o, ok := v["driver_opts"].(map[string]any); ok {
					for k, value := range o {
						options[k] = fmt.Sprint(value)
					}
				}
				r.localDriver(here, text(v["driver"]), options, v)
			}
		case "networks":
			for _, name := range sorted(items) {
				v, ok := items[name].(map[string]any)
				if !ok {
					continue
				}
				here := pointer(at, name)
				if v["external"] == true && (text(v["name"]) == "host" || text(v["name"]) == "" && name == "host") || text(v["driver"]) == "host" {
					r.know(here, "shares a namespace with the host: network", v, knownNetwork)
					continue
				}
				if driver := text(v["driver"]); driver != "" && driver != "bridge" && driver != "overlay" && driver != "none" {
					r.add(here, "uses a network driver that may reach the host's network: "+quote(driver), v)
				}
			}
		case "secrets", "configs":
			for _, name := range sorted(items) {
				if v, ok := items[name].(map[string]any); ok && v["file"] != nil {
					r.hostPath(pointer(at, name, "file"), doesRead, text(v["file"]), v)
				}
			}
		case "name", "version", "include", "models":
		default:
			if !strings.HasPrefix(section, "x-") {
				r.unclear(at, section, model[section])
			}
		}
	}
}

func (r *reach) service(at string, s map[string]any) {
	for _, key := range sorted(s) {
		v, here := s[key], pointer(at, key)
		switch key {
		case "privileged":
			if v != nil && v != false {
				r.know(here, "asks for a privileged container", v, knownPrivate)
			}
		case "cap_add":
			each(here, v, r.capability)
		case "security_opt":
			each(here, v, r.securityOption)
		case "devices", "device_cgroup_rules", "gpus":
			each(here, v, r.device)
		case "deploy":
			if v, ok := dig(v, "resources", "reservations", "devices"); ok {
				each(pointer(here, "resources", "reservations", "devices"), v, r.device)
			}
		case "volumes":
			each(here, v, r.composeVolume)
		case "volumes_from":
			each(here, v, func(at string, v any) {
				if name := text(v); strings.HasPrefix(name, "container:") {
					r.add(at, "mounts the volumes of another container: "+quote(strings.TrimPrefix(name, "container:")), v)
				}
			})
		case "network_mode":
			r.namespace(here, "network", text(v), knownNetwork)
		case "pid":
			r.namespace(here, "PID", text(v), knownPID)
		case "ipc":
			r.namespace(here, "IPC", text(v), "")
		case "uts":
			r.namespace(here, "UTS", text(v), "")
		case "userns_mode":
			r.namespace(here, "user", text(v), "")
		case "cgroup":
			r.namespace(here, "cgroup", text(v), "")
		case "cgroup_parent":
			r.add(here, "runs in a cgroup of its choice: "+quote(text(v)), v)
		case "use_api_socket":
			if v != false {
				r.add(here, "gives access to the host's Docker", v)
			}
		case "provider":
			r.add(here, "runs a command on the host: a Compose provider", v)
		case "runtime":
			if name := text(v); name != "" && name != "runc" {
				r.unclear(here, name, v)
			}
		case "credential_spec":
			r.unclear(here, key, v)
		case "env_file", "label_file":
			each(here, v, func(at string, v any) {
				name := text(v)
				if m, ok := v.(map[string]any); ok {
					name = text(m["path"])
				}
				r.hostPath(at, doesRead, name, v)
			})
		case "post_start", "pre_start", "pre_stop":
			each(here, v, func(at string, v any) {
				if m, ok := v.(map[string]any); ok && m["privileged"] != nil && m["privileged"] != false {
					r.know(pointer(at, "privileged"), "runs a privileged command", v, knownPrivate)
				}
			})
		case "build":
			r.composeBuild(here, v)
		default:
			if !composeHarmless[key] && !strings.HasPrefix(key, "x-") {
				r.unclear(here, key, v)
			}
		}
	}
}

func (r *reach) composeVolume(at string, v any) {
	m, ok := v.(map[string]any)
	if !ok {
		r.shortVolume(at, text(v))
		return
	}
	r.source(at, text(m["type"]), text(m["source"]), v)
}

func (r *reach) composeBuild(at string, v any) {
	b, ok := v.(map[string]any)
	if !ok {
		b = map[string]any{"context": v}
	}
	context := text(b["context"])
	if filepath.IsAbs(context) && b["dockerfile_inline"] == nil {
		dockerfile := text(b["dockerfile"])
		if dockerfile == "" {
			dockerfile = "Dockerfile"
			if _, out := r.outside(context); !out {
				r.hostPath(at, doesBuild, context+"/"+dockerfile, context)
			}
		}
		r.ignoreFiles(at, context, r.from(context, dockerfile))
	}
	for _, key := range sorted(b) {
		v, here := b[key], pointer(at, key)
		switch key {
		case "context":
			r.buildContext(here, context, v)
		case "dockerfile":
			if name := text(v); filepath.IsAbs(name) {
				r.hostPath(here, doesBuild, name, v)
			} else if filepath.IsAbs(context) {
				r.hostPath(here, doesBuild, context+"/"+name, v)
			}
		case "additional_contexts":
			switch x := v.(type) {
			case map[string]any:
				for _, name := range sorted(x) {
					r.buildContext(pointer(here, name), text(x[name]), x[name])
				}
			default:
				each(here, v, func(at string, v any) { _, p, _ := strings.Cut(text(v), "="); r.buildContext(at, p, v) })
			}
		case "cache_from":
			each(here, v, func(at string, v any) { r.buildCache(at, doesRead, text(v)) })
		case "ssh":
			switch x := v.(type) {
			case map[string]any:
				for _, name := range sorted(x) {
					r.buildKeys(pointer(here, name), name+"="+text(x[name]))
				}
			default:
				each(here, v, func(at string, v any) { r.buildKeys(at, text(v)) })
			}
		case "cache_to":
			each(here, v, func(at string, v any) { r.buildCache(at, doesWrite, text(v)) })
		case "network":
			r.namespace(here, "network", text(v), "")
		case "privileged":
			if v != false {
				r.know(here, "asks for a privileged build", v, knownPrivate)
			}
		case "entitlements":
			each(here, v, func(at string, v any) { r.add(at, "asks for a privileged build: "+quote(text(v)), v) })
		case "x-bake":
			// It has outputs, secrets and caches of its own.
			r.unclear(here, key, v)
		default:
			if !composeBuildHarmless[key] && !strings.HasPrefix(key, "x-") {
				r.unclear(here, key, v)
			}
		}
	}
}

func dig(v any, keys ...string) (any, bool) {
	for _, key := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, false
		}
		v = m[key]
	}
	return v, v != nil
}
