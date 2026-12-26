package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/lesomnus/cxz/internal/configtrust"
)

// trust is what one provision rendered: the documents it is about to act on,
// and what those documents ask for that needs a person to say yes.
//
// The decision is made once, against the configuration as a whole, because
// that is what the answer is about. Checking document by document asked the
// same question in waves, and -- worse -- the answer used to be a boolean on
// the project that never expired: a repository that later added `privileged`
// or a docker.sock mount was never asked again. See cxz#274.
type trust struct {
	rendered []byte
	findings []string
	// host is what of it reaches the host and is not among the findings, and
	// hostFindings is how a person is told.
	host         []access
	hostFindings []string

	// What preflight read, for [Manager.judge]: the configuration, where it is,
	// and the Compose files it names.
	config  map[string]any
	raw     []byte
	file    string
	compose []string

	// judged is whether the configuration is not all cxz's own, and model is its
	// Compose files as Compose resolves them, with the shared override.
	judged bool
	model  map[string]any
	// images is what the image adds, from [Manager.readImages], and missing the
	// images that are not here. It has an answer of its own: a container that
	// exists is started without looking at its image.
	images  []access
	missing []string
}

// hostConsent marks an answer that was given with what reaches the host in the
// question. One without it was given before cxz asked about that, to findings
// that did not name it, and is an answer to those only.
const hostConsent = "host:"

// saw records a document the provision rendered. The label travels with the
// findings so a person can tell which file is asking.
func (t *trust) saw(label string, doc map[string]any) error {
	b, err := trustDocument(label, doc)
	if err != nil {
		return err
	}
	t.rendered = append(t.rendered, b...)
	for _, f := range Findings(doc) {
		t.findings = append(t.findings, label+f)
	}
	return nil
}

// Digest identifies the configuration as rendered. Two uses, one value: a
// provision refuses to apply a changed configuration to a container that
// already exists, and consent is remembered for the content it was given for.
func (t *trust) Digest() string {
	sum := sha256.Sum256(t.rendered)
	return hex.EncodeToString(sum[:])
}

func trustDocument(label string, doc any) ([]byte, error) {
	b, err := json.Marshal(canonical(doc))
	return append([]byte(label), b...), err
}

// reaches records what the configuration asks of the host. What the findings
// already say is not said again.
func (t *trust) reaches(label string, found []access) {
	for _, a := range found {
		if a.known != "" && t.said(a) {
			continue
		}
		t.host = append(t.host, a)
		t.hostFindings = append(t.hostFindings, label+finding(a.at, a.what))
	}
}

// said reports a finding of the same kind for the same place: the argument, or
// the service, as the files of a service are merged and its lists renumbered.
func (t *trust) said(a access) bool {
	places := []string{fmt.Sprintf("%q: ", a.at)}
	if parts := strings.Split(a.at, "/"); len(parts) > 3 && parts[1] == "services" {
		at := strconv.Quote("/services/" + parts[2] + "/")
		places = []string{at[:len(at)-1]}
	} else if i, err := strconv.Atoi(parts[len(parts)-1]); err == nil && strings.HasPrefix(a.at, "/runArgs/") {
		// A flag, and its value after it.
		places = append(places, fmt.Sprintf("%q: ", item("/runArgs", i+1)))
	}
	for _, f := range t.findings {
		_, f, _ = strings.Cut(f, "  - ")
		if !strings.Contains(f, a.known) {
			continue
		}
		for _, place := range places {
			if strings.HasPrefix(f, place) {
				return true
			}
		}
	}
	return false
}

// consent is what an answer is remembered as. It goes by the configuration and,
// where that reaches the host, by what was found: a file that is included, a
// variable or a symbolic link can change what a configuration does without a
// change to it.
func (t *trust) consent() (string, error) {
	if len(t.host) == 0 {
		return t.Digest(), nil
	}
	h := sha256.New()
	h.Write([]byte(t.Digest()))
	keys, err := accessKeys(t.host)
	if err != nil {
		return "", err
	}
	for _, b := range keys {
		h.Write(b)
	}
	return hostConsent + hex.EncodeToString(h.Sum(nil)), nil
}

// consentTo is what an answer to what an image adds is remembered as. It goes
// by what is added and not by the image, so that one that was rebuilt and asks
// for the same is not asked about again.
func consentTo(images []access) (string, error) {
	if len(images) == 0 {
		return "", nil
	}
	keys, err := accessKeys(images)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	for _, b := range keys {
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// answer is what a caller said to what a start would do, which is about and,
// for the image, image.
type answer struct {
	about, image string
	yes          bool
}

// answer is the caller's to the question as it stands, or the question if they
// did not say yes and nobody has before. It is recorded by [trust.decide].
func (t *trust) answer(p *Project, yes bool) (answer, error) {
	about, err := t.consent()
	if err != nil {
		return answer{}, err
	}
	image, err := consentTo(t.images)
	if err != nil {
		return answer{}, err
	}
	out := answer{about, image, yes}
	asked := *p
	return out, t.decide(&asked, out)
}

// decide answers whether this provision may proceed, and records consent when
// it is given. Nothing to say yes to means nothing to ask, and a yes to
// something else is none.
func (t *trust) decide(p *Project, a answer) error {
	given, err := t.consent()
	if err != nil {
		return err
	}
	image, err := consentTo(t.images)
	if err != nil {
		return err
	}
	config := len(t.findings)+len(t.host) > 0 && p.TrustedConfig != given && !(a.yes && a.about == given)
	added := image != "" && p.TrustedImage != image && !(a.yes && a.image == image)
	if config || added {
		return t.required(config, added)
	}
	if a.yes && len(t.findings)+len(t.host) > 0 {
		p.TrustedConfig = given
	}
	if a.yes && image != "" {
		p.TrustedImage = image
	}
	return nil
}

// required is the question, without what has been answered.
func (t *trust) required(config, image bool) error {
	var out []string
	if config {
		out = slices.Concat(t.findings, t.hostFindings)
	}
	if image {
		label := fmt.Sprintf("configuration %q, what its image adds:", t.file)
		for _, a := range t.images {
			out = append(out, label+finding(a.at, a.what))
		}
	}
	classes := make([]configtrust.Class, len(out))
	for i, line := range out {
		classes[i] = findingClass(line)
	}
	return &configtrust.Required{Findings: out, Classes: classes}
}

// findingClasses are the classes of what is said, by how it begins. All of it is
// written in this package.
var findingClasses = []struct {
	begins string
	class  configtrust.Class
}{
	{"mounts a host path", configtrust.Path},
	{"reads a file outside", configtrust.Path},
	{"builds from a path outside", configtrust.Path},
	{"writes a file outside", configtrust.Path},
	{"mounts a path of the node", configtrust.Path},
	{"runs a command on the host", configtrust.Command},
	{"runs or reads a file", configtrust.Command},
	{"host-side initialization command", configtrust.Command},
	{"gives access to the host's Docker", configtrust.Engine},
	{"Docker socket", configtrust.Engine},
	{"asks for a privileged", configtrust.Privilege},
	{"runs a privileged", configtrust.Privilege},
	{"privileged container", configtrust.Privilege},
	{"adds capabilities", configtrust.Privilege},
	{"SYS_ADMIN", configtrust.Privilege},
	{"changes the confinement", configtrust.Privilege},
	{"gives access to a device", configtrust.Privilege},
	{"gives access to devices", configtrust.Privilege},
	{"runs in a cgroup", configtrust.Privilege},
	{"acts in the cluster", configtrust.Privilege},
	{"shares a namespace", configtrust.Namespace},
	{"joins the", configtrust.Namespace},
	{"host network", configtrust.Namespace},
	{"host PID", configtrust.Namespace},
	{"uses a network driver", configtrust.Namespace},
	{"listens on a port of the node", configtrust.Namespace},
	{"mounts a volume of the cxz installation", configtrust.Data},
	{"mounts the volumes of another container", configtrust.Data},
	{"mounts a volume of the namespace", configtrust.Data},
	{"reads a Secret", configtrust.Data},
	{"reads a credential", configtrust.Data},
}

// findingClass is the class of a line that [finding] made.
func findingClass(line string) configtrust.Class {
	_, line, _ = strings.Cut(line, "  - ")
	quoted, err := strconv.QuotedPrefix(line)
	if err != nil {
		return configtrust.Unknown
	}
	what := strings.TrimPrefix(line[len(quoted):], ": ")
	for _, v := range findingClasses {
		if strings.HasPrefix(what, v.begins) {
			if v.class == configtrust.Path && strings.HasSuffix(what, `/docker.sock"`) {
				return configtrust.Engine
			}
			return v.class
		}
	}
	return configtrust.Unknown
}

func finding(at, what string) string { return fmt.Sprintf("  - %q: %s", at, what) }

// canonical orders maps so that the same configuration renders to the same
// bytes. encoding/json already sorts map keys; this exists for the slices it
// does not touch and to keep the digest readable as a decision about content.
func canonical(v any) any {
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make(map[string]any, len(x))
		for _, k := range keys {
			out[k] = canonical(x[k])
		}
		return out
	case []any:
		out := make([]any, 0, len(x))
		for _, e := range x {
			out = append(out, canonical(e))
		}
		return out
	}
	return v
}

// Findings names what a rendered configuration asks for that cxz will not do
// unless it is told to, by its keys and by markers in its text. What needs
// reading, such as a mount, is [reach]'s. An answer remembered without
// [hostConsent] stands for as long as this finds the same, so what else is to be
// found belongs there and not here.
//
// It reports JSON Pointer locations, never configuration
// values, and detection stays conservative (including string markers) because
// it is a question to ask a person, not a sandbox.
func Findings(cfg map[string]any) []string {
	var findings []string
	add := func(path, reason string) { findings = append(findings, finding(path, reason)) }
	var walk func(any, string)
	walk = func(v any, path string) {
		switch x := v.(type) {
		case map[string]any:
			keys := make([]string, 0, len(x))
			for key := range x {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				value := x[key]
				child := path + "/" + strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
				switch {
				case key == "privileged" && value == true:
					add(child, "privileged container requested")
				case key == "initializeCommand":
					add(child, "host-side initialization command configured")
				case key == "network_mode" && value == "host":
					add(child, "host network namespace requested")
				case key == "pid" && value == "host":
					add(child, "host PID namespace requested")
				}
				walk(value, child)
			}
		case []any:
			for i, value := range x {
				child := path + "/" + strconv.Itoa(i)
				if flag, ok := value.(string); ok && i+1 < len(x) && x[i+1] == "host" {
					switch flag {
					case "--network", "--net":
						add(child, "host network namespace requested (next array item)")
					case "--pid":
						add(child, "host PID namespace requested (next array item)")
					}
				}
				walk(value, child)
			}
		case string:
			for _, rule := range []struct{ marker, reason string }{
				{"docker.sock", "Docker socket reference detected"},
				{"--privileged", "privileged container flag detected"},
				{"--network=host", "host network flag detected"},
				{"--pid=host", "host PID flag detected"},
				{"SYS_ADMIN", "SYS_ADMIN capability reference detected"},
			} {
				if strings.Contains(x, rule.marker) {
					add(path, rule.reason)
				}
			}
		}
	}
	walk(cfg, "")
	return findings
}
