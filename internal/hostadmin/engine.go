package hostadmin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/engine"
	"github.com/lesomnus/cxz/internal/projectconfig"
	"github.com/lesomnus/cxz/internal/settings"
)

const maxOverride = 256 * 1024

// newOverride is where an override that a browser starts is kept, relative to
// settings.jsonc.
const newOverride = "docker-engine.yaml"

// leftOverride says what a browser left in newOverride, by its digest. While the
// file still has it, it is not somebody else's to be asked about.
const leftOverride = ".docker-engine.web"

// hostReach are the options of the engine's service that give it more of the
// host than the engine needs: its files, its devices, or what of the kernel the
// process may use, and what the process is. A browser leaves them as the host has
// them.
var hostReach = []string{"cap_add", "command", "devices", "security_opt", "sysctls", "volumes"}

// Engine is the settings of the shared Docker engine as the host has them, which
// are what `cxz docker up` applies. Saving them changes no engine; projects and
// the engine have the settings that were applied last.
type Engine struct {
	Root string
	// Publish does what `cxz docker` does by that name: "sync", "up" or "down".
	Publish func(ctx context.Context, op string) error
	// Running is whether the engine runs, and so has work to interrupt.
	Running func(context.Context) (bool, error)
}

type EngineSettings struct {
	// Mode is "dind" or "off", and Image and Override as they are written, empty
	// for the defaults.
	Mode     string `json:"mode"`
	Image    string `json:"image"`
	Override string `json:"override"`
}

type EngineDocument struct {
	Mode  string `json:"mode"`
	Image string `json:"image"`
	// Overridden is whether there is an override. What it says may be a
	// credential of a proxy, and is read as a shared file is: apart, and with
	// the trust that a change needs.
	Overridden   bool `json:"overridden"`
	override     string
	DefaultImage string `json:"default_image"`
	// OverrideLocked is why the override is not a browser's to edit.
	OverrideLocked string `json:"override_locked,omitempty"`
	// HostOnly are the options of the override that a browser cannot change.
	HostOnly []string `json:"host_only"`
	Revision string   `json:"revision"`
	// Error is why these settings could not be applied.
	Error string `json:"error,omitempty"`
}

type engineInput struct {
	EngineSettings
	Revision string `json:"revision"`
}

type engineRevisionInput struct {
	Revision string `json:"revision"`
}

type engineOverride struct {
	Override string `json:"override"`
}

type engineApply struct {
	Revision string `json:"revision"`
	// Interrupt agrees to end what runs in the engine.
	Interrupt bool `json:"interrupt"`
}

func (e Engine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method + " " + strings.TrimPrefix(r.URL.Path, Prefix+"engine") {
	case "GET ":
		Read(func(*http.Request) (EngineDocument, error) { return e.read() })(w, r)
	case "POST /open":
		Change(1<<10, e.open)(w, r)
	case "PUT ":
		Change(2*maxOverride, e.save)(w, r)
	case "POST /apply":
		Change(1<<10, e.apply)(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (e Engine) config() (settings.Config, error) {
	cfg, err := settings.Load(e.Root)
	if err != nil {
		return cfg, ErrSettings
	}
	return cfg, nil
}

func (e Engine) read() (EngineDocument, error) {
	cfg, err := e.config()
	if err != nil {
		return EngineDocument{}, err
	}
	return e.document(cfg.Docker)
}

func (e Engine) document(c engine.Config) (EngineDocument, error) {
	fallback, err := engine.Config{}.Snapshot(e.Root)
	if err != nil {
		return EngineDocument{}, err
	}
	out := EngineDocument{Mode: c.Mode, Image: c.Image, Overridden: c.Compose != "", DefaultImage: fallback.Image, HostOnly: hostReach}
	if out.Mode == "" {
		out.Mode = fallback.Mode
	}
	if c.Compose != "" {
		if name, err := e.override(c); err != nil {
			out.OverrideLocked = err.Error()
		} else if data, err := os.ReadFile(filepath.Join(e.Root, name)); err != nil && !os.IsNotExist(err) {
			return out, err
		} else if len(data) > maxOverride {
			out.OverrideLocked = "the override is larger than 256 KiB"
		} else {
			out.override = string(data)
		}
	}
	out.Revision = engineRevision(c, out.override)
	if _, err := c.Snapshot(e.Root); err != nil {
		out.Error = Plain(err)
	}
	return out, nil
}

// override is the file with the override, relative to the state directory. One
// elsewhere on the host is not a browser's to read or write.
func (e Engine) override(c engine.Config) (string, error) {
	locked := errors.New("the override is a file outside this installation's state directory; it is edited on the host")
	name := c.Compose
	if filepath.IsAbs(name) {
		root, err := filepath.Abs(e.Root)
		if err != nil {
			return "", err
		}
		if name, err = filepath.Rel(root, name); err != nil {
			return "", locked
		}
	}
	name = filepath.Clean(name)
	if !filepath.IsLocal(name) || name == "." || strings.HasPrefix(name, "~") {
		return "", locked
	}
	// Beside it are cxz's own files, which are not to be shown or written as an
	// override because settings.jsonc names one.
	if ext := filepath.Ext(name); ext != ".yaml" && ext != ".yml" {
		return "", errors.New("the override is not a .yaml file; it is edited on the host")
	}
	for part := name; part != "."; part = filepath.Dir(part) {
		info, err := os.Lstat(filepath.Join(e.Root, part))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 || part == name && !info.Mode().IsRegular() {
			return "", locked
		}
	}
	return name, nil
}

func (e Engine) locked(revision string, run func(settings.Config, EngineDocument) (EngineDocument, string, error)) (EngineDocument, string, error) {
	lock, err := core.Lock(filepath.Join(e.Root, "settings.lock"))
	if err != nil {
		return EngineDocument{}, "", Refuse(http.StatusConflict, "the host's settings are being changed by something else; try again")
	}
	defer lock.Close()
	cfg, err := e.config()
	if err != nil {
		return EngineDocument{}, "", err
	}
	have, err := e.document(cfg.Docker)
	if err != nil {
		return EngineDocument{}, "", err
	}
	if have.Revision != revision {
		return EngineDocument{}, "", Refuse(http.StatusConflict, "the engine's settings have changed on the host; look at them again")
	}
	return run(cfg, have)
}

func (e Engine) open(_ context.Context, v engineRevisionInput) (engineOverride, string, error) {
	have, _, err := e.locked(v.Revision, func(_ settings.Config, have EngineDocument) (EngineDocument, string, error) {
		if have.OverrideLocked != "" {
			return have, "", Refuse(http.StatusConflict, have.OverrideLocked)
		}
		return have, "", nil
	})
	if err != nil {
		return engineOverride{}, "", err
	}
	return engineOverride{have.override}, "opened the engine's override", nil
}

func (e Engine) save(_ context.Context, v engineInput) (EngineDocument, string, error) {
	return e.locked(v.Revision, func(cfg settings.Config, have EngineDocument) (EngineDocument, string, error) {
		var none EngineDocument
		if v.Mode != "dind" && v.Mode != "off" {
			return none, "", Refuse(http.StatusBadRequest, "the mode is dind or off")
		}
		next := cfg.Docker
		next.Mode, next.Image = v.Mode, strings.TrimSpace(v.Image)
		if err := next.Validate(); err != nil {
			return none, "", Refuse(http.StatusUnprocessableEntity, err.Error())
		}
		var said []string
		if v.Mode == have.Mode {
			next.Mode = cfg.Docker.Mode // A default stays one.
		} else {
			said = append(said, fmt.Sprintf("mode %s to %s", have.Mode, v.Mode))
		}
		if next.Image != have.Image {
			said = append(said, fmt.Sprintf("image %q to %q", have.Image, next.Image))
		}
		if v.Override != have.override {
			said = append(said, "the override")
			if have.OverrideLocked != "" {
				return none, "", Refuse(http.StatusConflict, have.OverrideLocked)
			}
			if err := checkOverride(have.override, v.Override); err != nil {
				return none, "", err
			}
			if next.Compose == "" {
				next.Compose = newOverride
			}
			name, err := e.override(next)
			if err != nil {
				return none, "", Refuse(http.StatusConflict, err.Error())
			}
			path := filepath.Join(e.Root, name)
			if strings.TrimSpace(v.Override) == "" {
				// The file stays as it was: it may be somebody's own.
				next.Compose = ""
			} else if cfg.Docker.Compose == "" {
				if data, err := os.ReadFile(path); !os.IsNotExist(err) && (err != nil || !e.left(data)) {
					return none, "", Refuse(http.StatusConflict, name+" is already in the state directory and not in use; select or remove it on the host")
				}
			}
			if next.Compose != "" {
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					return none, "", err
				}
				if err := core.WriteFile(path, []byte(v.Override)); err != nil {
					return none, "", err
				}
			}
			if err := e.leave(name, v.Override, have.override, next.Compose == ""); err != nil {
				return none, "", err
			}
		}
		if len(said) == 0 {
			return have, "engine settings, unchanged", nil
		}
		if next != cfg.Docker {
			cfg.Docker = next
			if err := settings.Save(e.Root, cfg); err != nil {
				return none, "", err
			}
		}
		out, err := e.document(cfg.Docker)
		return out, "engine settings: " + strings.Join(said, ", "), err
	})
}

// leave notes what is in the file name now that a browser wrote after to it, or
// cleared it with before in it. The one it clears is only noted if a browser made
// it: another may be somebody's own.
func (e Engine) leave(name, after, before string, cleared bool) error {
	if name != newOverride {
		return nil
	}
	path := filepath.Join(e.Root, leftOverride)
	if cleared {
		if _, err := os.Lstat(path); err != nil {
			return nil
		}
		after = before
	}
	return core.WriteFile(path, []byte(digest(after)))
}

func (e Engine) left(data []byte) bool {
	is, err := os.ReadFile(filepath.Join(e.Root, leftOverride))
	return err == nil && string(is) == digest(string(data))
}

// checkOverride takes an override that cxz would, and that reaches no more of the
// host than the one before.
func checkOverride(before, after string) error {
	was, had, err := engineOptions(before)
	if err != nil {
		// What it lets the engine reach cannot be told.
		return Refuse(http.StatusUnprocessableEntity, "the override on the host cannot be read; correct it there")
	}
	// Only this text is read for it, and nothing of the host.
	is, has, err := engineOptions(after)
	if err != nil {
		line, _, _ := strings.Cut(err.Error(), "\n")
		return Refuse(http.StatusUnprocessableEntity, line)
	}
	if added := slices.DeleteFunc(has, func(name string) bool { return slices.Contains(had, name) }); len(added) > 0 {
		return Refuse(http.StatusForbidden, "the engine would be given variables of the host's environment ("+strings.Join(added, ", ")+") for this, so it is added on the host only")
	}
	var changed []string
	for _, name := range hostReach {
		if !reflect.DeepEqual(was[name], is[name]) {
			changed = append(changed, name)
		}
	}
	if len(changed) > 0 {
		return Refuse(http.StatusUnprocessableEntity, strings.Join(changed, ", ")+" of the engine can only be changed on the host: it gives the engine more of the host")
	}
	return nil
}

// engineOptions are the options of the engine's service, and the variables of the
// environment of whoever starts it that Compose would fill in: the ones named
// without a value, and any "$NAME".
func engineOptions(override string) (options map[string]any, variables []string, err error) {
	if strings.TrimSpace(override) == "" {
		return nil, nil, nil
	}
	if len(override) > maxOverride {
		return nil, nil, errors.New("the override is larger than 256 KiB")
	}
	var v map[string]any
	if err := yaml.Unmarshal([]byte(override), &v); err != nil {
		return nil, nil, err
	}
	data, err := json.Marshal(v)
	if err != nil {
		return nil, nil, err
	}
	if err := (engine.Spec{Mode: "dind", Override: data}).Validate(); err != nil {
		return nil, nil, err
	}
	var parsed struct{ Services map[string]map[string]any }
	if err := json.NewDecoder(bytes.NewReader(data)).Decode(&parsed); err != nil {
		return nil, nil, err
	}
	use, err := projectconfig.HostUses(newOverride, data)
	return parsed.Services["dind"], use.Variables, err
}

func (e Engine) apply(ctx context.Context, v engineApply) (EngineDocument, string, error) {
	return e.locked(v.Revision, func(_ settings.Config, have EngineDocument) (EngineDocument, string, error) {
		if have.Error != "" {
			return EngineDocument{}, "", Refuse(http.StatusUnprocessableEntity, have.Error)
		}
		running, err := e.Running(ctx)
		if err != nil {
			return EngineDocument{}, "", err
		}
		if running && !v.Interrupt {
			return EngineDocument{}, "", Refuse(http.StatusConflict, "the engine is running; applying other settings ends the builds and containers in it, which has to be agreed to")
		}
		ops := []string{"up"}
		if have.Mode == "off" {
			ops = []string{"sync", "down"}
		}
		said := fmt.Sprintf("applied engine settings: mode %s, image %q", have.Mode, have.Image)
		for i, op := range ops {
			if err := e.Publish(ctx, op); err != nil {
				if i == 0 {
					said = "did not apply engine settings"
				}
				return EngineDocument{}, said, err
			}
		}
		return have, said, nil
	})
}

func engineRevision(c engine.Config, override string) string {
	data, _ := json.Marshal([]string{c.Mode, c.Image, c.Compose, override})
	return digest(string(data))
}

func digest(data string) string {
	sum := sha256.Sum256([]byte(data))
	return hex.EncodeToString(sum[:16])
}
