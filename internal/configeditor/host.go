package configeditor

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/projectconfig"
	"github.com/lesomnus/cxz/internal/settings"
)

// Topic is where [Editor.Host] is among the host's settings.
const Topic = "devcontainer"

// Standing is what an installation gives the projects' containers.
type Standing struct {
	// Compose is whether there is a shared Compose override, and Locked why a
	// browser cannot edit it.
	Compose       bool   `json:"compose"`
	ComposeLocked string `json:"compose_locked,omitempty"`
	// Template is whether the default template is the installation's own.
	Template       bool   `json:"template"`
	TemplateLocked string `json:"template_locked,omitempty"`
}

type hostInput struct {
	Revision string `json:"revision"`
	Files    Files  `json:"files"`
	// Agreed are the findings that the person was shown and accepted.
	Agreed []string `json:"agreed,omitempty"`
}

// Host is the same editor for a browser, which has less of a say than whoever
// edits the files on the host.
//
// What a file makes the host itself do is not a browser's to add: to read other
// files or variables of the environment, or to run a command. What it gives to
// containers is what these files are for, so the parts that reach the host are
// asked about by whoever adds them. That is an answer for the files: each project
// is still asked before a container of it gets any of this.
func (e Editor) Host() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + strings.TrimPrefix(r.URL.Path, hostadmin.Prefix+Topic) {
		case "GET ":
			hostadmin.Read(func(*http.Request) (Standing, error) { return e.standing() })(w, r)
		case "GET /compose", "GET /template":
			hostadmin.Read(func(r *http.Request) (Document, error) {
				out, status, err := e.open(r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:], true)
				if err != nil {
					return out, hostadmin.Refuse(status, hostadmin.Plain(err))
				}
				return out, nil
			})(w, r)
		case "PUT /compose":
			hostadmin.Change(2*projectconfig.MaxTemplateBytes, func(ctx context.Context, v hostInput) (Result, string, error) {
				return e.save(ctx, "compose", v)
			})(w, r)
		case "PUT /template":
			hostadmin.Change(2*projectconfig.MaxTemplateBytes, func(ctx context.Context, v hostInput) (Result, string, error) {
				return e.save(ctx, "template", v)
			})(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

func templateRuns(use projectconfig.HostUse) string {
	return "the template runs a command on the host (" + strings.Join(use.Commands, ", ") + "), so it is changed there"
}

func (e Editor) standing() (Standing, error) {
	var out Standing
	cfg, err := settings.Load(e.Root)
	if err != nil {
		return out, hostadmin.ErrSettings
	}
	if v, err := e.read("compose", cfg); err != nil {
		out.Compose, out.ComposeLocked = true, hostadmin.Plain(err)
	} else {
		out.Compose = v.exists
		if err := v.notLinked(); err != nil {
			out.ComposeLocked = hostadmin.Plain(err)
		}
	}
	template, err := projectconfig.ReadTemplate(e.Root)
	if err != nil {
		out.Template, out.TemplateLocked = true, hostadmin.Plain(err)
		return out, nil
	}
	out.Template = template != nil
	if use, err := template.HostUses(); err != nil {
		out.TemplateLocked = hostadmin.Plain(err)
	} else if len(use.Commands) > 0 {
		out.TemplateLocked = templateRuns(use)
	}
	return out, nil
}

func (e Editor) save(ctx context.Context, kind string, v hostInput) (Result, string, error) {
	if v.Revision == "" || v.Files == nil {
		return Result{}, "", hostadmin.Refuse(http.StatusBadRequest, "a revision and the files are required")
	}
	name := map[string]string{"compose": "the shared Compose override", "template": "the default devcontainer template"}[kind]
	var agreed []string
	result, status, err := e.apply(ctx, kind, Document{Revision: v.Revision, Files: v.Files}, func(c change) error {
		found, err := e.adds(ctx, c)
		if err != nil {
			return hostadmin.Refuse(http.StatusUnprocessableEntity, hostadmin.Plain(err))
		}
		if slices.ContainsFunc(found, func(line string) bool { return !slices.Contains(v.Agreed, line) }) {
			return &hostadmin.Refused{Status: http.StatusConflict, Reason: name + " asks for access to the host, which has to be agreed to", Findings: found}
		}
		agreed = found
		return nil
	})
	if err != nil {
		if refused := (*hostadmin.Refused)(nil); !errors.As(err, &refused) {
			err = hostadmin.Refuse(status, hostadmin.Plain(err))
		}
		return Result{}, "", err
	}
	if result.Error != "" {
		result.Error = hostadmin.Plain(errors.New(result.Error))
	}
	said := name + " saved"
	if len(v.Files) == 0 {
		said = name + " reset to the built-in one"
	}
	if len(agreed) > 0 {
		said += ", agreeing to access to the host: " + named(agreed)
	}
	if !result.Published {
		said += ", not published"
	}
	return result, said, nil
}

// How much of what was agreed to is named in the log, which one request must not
// flood. What is left out is counted.
const maxNamed = 16 << 10

// named is findings in one line. They hold no values but the paths, names and
// options that make them findings, quoted.
func named(findings []string) string {
	var out strings.Builder
	for i, line := range findings {
		line = strings.Join(strings.Fields(line), " ")
		if out.Len()+len(line) > maxNamed {
			fmt.Fprintf(&out, "; and %d more that are too long to name", len(findings)-i)
			break
		}
		if i > 0 {
			out.WriteString("; ")
		}
		out.WriteString(line)
	}
	return out.String()
}

// hostOnly refuses what a browser adds that the host, or the Manager in its
// place, would do itself.
func hostOnly(c change) error {
	is, err := uses(c.path, c.after)
	if err != nil {
		return hostadmin.Refuse(http.StatusUnprocessableEntity, first(err))
	}
	// Files that cannot be read have nothing in them that may stay.
	was, _ := uses(c.path, c.before)
	if c.path == "" && len(is.Commands) > 0 && !maps.EqualFunc(c.before, c.after, func(a, b projectconfig.TemplateFile) bool {
		return a.Executable == b.Executable && string(a.Data) == string(b.Data)
	}) {
		// Any of its files may be what the command runs.
		return hostadmin.Refuse(http.StatusForbidden, templateRuns(is))
	}
	var what []string
	for _, v := range []struct {
		does    string
		is, was []string
	}{
		{"read other files", is.Files, was.Files},
		{"read variables of its environment", is.Variables, was.Variables},
		{"run a command", is.Commands, was.Commands},
	} {
		if added := slices.DeleteFunc(v.is, func(s string) bool { return slices.Contains(v.was, s) }); len(added) > 0 {
			what = append(what, v.does+" ("+strings.Join(added, ", ")+")")
		}
	}
	// Nor is a variable that is there used for something else: what it holds would
	// be told by the finding or the error that this makes.
	if len(what) == 0 && slices.ContainsFunc(is.Filled, func(s string) bool { return !slices.Contains(was.Filled, s) }) {
		what = append(what, "fill in variables of its environment ("+strings.Join(is.Variables, ", ")+") in another place")
	}
	if len(what) > 0 {
		return hostadmin.Refuse(http.StatusForbidden, "the host itself would "+strings.Join(what, " and ")+" for this, so it is added on the host only")
	}
	return nil
}

func uses(path string, files Files) (projectconfig.HostUse, error) {
	if path != "" {
		// Which file it is would be in what is wrong with it.
		return projectconfig.HostUses(projectconfig.Filename, files[projectconfig.Filename].Data)
	}
	if len(files) == 0 {
		return projectconfig.HostUse{}, nil
	}
	return (&projectconfig.DefaultTemplate{Files: files}).HostUses()
}

// adds are the findings of a change that were not there before it.
func (e Editor) adds(ctx context.Context, c change) ([]string, error) {
	if e.Access == nil {
		return nil, errors.New("what this asks of the host cannot be told")
	}
	is, err := e.Access(ctx, c.spec)
	if err != nil || len(is) == 0 {
		return nil, err
	}
	was := projectconfig.Spec{}
	if c.path != "" {
		was, _ = projectconfig.SnapshotFile(c.path, c.before[projectconfig.Filename].Data)
	} else if t := (&projectconfig.DefaultTemplate{Files: c.before}); t.Validate() == nil {
		was.Template = t
	}
	// One that cannot be read has not been agreed to.
	had, _ := e.Access(ctx, was)
	// One that only moved in its list is no other. It may be of a variable of the
	// host, which is not to be told for having moved.
	for i := range had {
		had[i] = position.ReplaceAllString(had[i], "/-$1\":")
	}
	return slices.DeleteFunc(is, func(line string) bool {
		return slices.Contains(had, position.ReplaceAllString(line, "/-$1\":"))
	}), nil
}

// position is a place in a list, in the pointer that a finding has.
var position = regexp.MustCompile(`/\d+(/[^"]*)?":`)

// first is the first line of an error. The lines after it quote a file.
func first(err error) string {
	line, _, _ := strings.Cut(err.Error(), "\n")
	return line
}
