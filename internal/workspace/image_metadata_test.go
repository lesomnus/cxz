package workspace

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/configtrust"
)

// The CLI's part, as devcontainers/cli 0.89.0 does it: look at the image here,
// then ask its registry, then pull.
const metadataCLI = `#!/bin/sh
echo "$1" >>"$RIG/cli"
[ "$1" = read-configuration ] || exit 1
while [ $# -gt 0 ]; do
	case "$1" in
	--config) config=$2 ;;
	--docker-path) docker=$2 ;;
	esac
	shift
done
cp "$config" "$RIG/asked"
if "$docker" inspect --type image "example.invalid/image:1"; then
	from=$RIG/local
else
	from=$RIG/remote
	[ -e "$from" ] || "$docker" pull "example.invalid/image:1" || exit 1
fi
printf '{"mergedConfiguration":%s}\n' "$(cat "$from")"
`

const metadataDocker = `#!/bin/sh
case "$1 $2 $3" in
"inspect --type image") [ -e "$RIG/pulled" ] || exit 1 ;;
"pull --quiet --") echo "$4" >>"$RIG/pulled" ;;
"network "*|"volume "*|"run "*) exit 1 ;;
esac
`

// newImageRig is a project without a container, whose image says what the files
// `remote` and `local` have: at its registry, and once it is here.
func newImageRig(t *testing.T, config string, says map[string]string) *startRig {
	r := newStartRig(t, "")
	for name, text := range map[string]string{"docker": metadataDocker, "devcontainer": metadataCLI} {
		if err := os.WriteFile(filepath.Join(r.dir, name), []byte(text), 0700); err != nil {
			t.Fatal(err)
		}
	}
	p := r.project(t)
	p.ContainerID = ""
	if err := r.save(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	r.configure(t, config)
	for name, text := range says {
		r.put(t, name, text)
	}
	return r
}

func (r *startRig) put(t *testing.T, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, name), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func (r *startRig) said(name string) string {
	b, _ := os.ReadFile(filepath.Join(r.dir, name))
	return string(b)
}

func (r *startRig) try(yes bool) error {
	_, err := r.StartContainer(context.Background(), &api.ProjectRequest{Workspace: r.id, TrustConfig: yes})
	return err
}

const imageConfig = `{"image":"example.invalid/image:1"}`

func TestWhatAnImageAddsIsAskedAbout(t *testing.T) {
	adds := `{"privileged":true,"capAdd":["SYS_PTRACE"],"securityOpt":["seccomp=unconfined"],"mounts":["type=bind,source=/,target=/host",{"type":"volume","source":"dind","target":"/var/lib/docker"}]}`
	r := newImageRig(t, imageConfig, map[string]string{"remote": adds, "local": adds})
	err := r.try(false)
	if !configtrust.IsRequired(err) {
		t.Fatal(err)
	}
	for _, v := range []string{"what its image adds", `"/image/privileged"`, "SYS_PTRACE", "seccomp=unconfined", `"/image/mounts/0": mounts a host path outside the workspace: "/"`} {
		if !strings.Contains(err.Error(), v) {
			t.Errorf("%q is not said: %v", v, err)
		}
	}
	if strings.Contains(err.Error(), "dind") {
		t.Error("an ordinary volume is asked about")
	}
	if p := r.project(t); r.said("pulled") != "" || p.Job.State != "" || p.TrustedImage != "" {
		t.Fatalf("something was made of it before anyone said yes: %q %+v", r.said("pulled"), p)
	}
	// The yes gets as far as making things, which this docker refuses.
	if err = r.try(true); err == nil || configtrust.IsRequired(err) {
		t.Fatal(err)
	}
	if p := r.project(t); r.said("pulled") != "example.invalid/image:1\n" || p.TrustedImage == "" || p.TrustedConfig != "" {
		t.Fatalf("%q %+v", r.said("pulled"), p)
	}
	// Once. Another image that asks for the same is no new question; one that
	// asks for more is.
	if err = r.try(false); configtrust.IsRequired(err) {
		t.Fatal("asked again:", err)
	}
	r.put(t, "local", `{"privileged":true}`)
	if err = r.try(false); !configtrust.IsRequired(err) {
		t.Fatal("the image changed and nobody was asked:", err)
	}
	if strings.Contains(r.said("cli"), "up") {
		t.Fatal("the CLI was told to make a container")
	}
}

func TestAnOrdinaryImageIsNotAskedAbout(t *testing.T) {
	adds := `{"remoteUser":"node","containerEnv":{"A":"b"},"customizations":{"vscode":[{}]},"postCreateCommands":["true"],"entrypoints":["/x"],"init":true}`
	r := newImageRig(t, imageConfig, map[string]string{"remote": adds, "local": adds})
	if err := r.try(false); err == nil || configtrust.IsRequired(err) || r.said("pulled") == "" {
		t.Fatal(err)
	}
	if p := r.project(t); p.TrustedImage != "" {
		t.Fatal(p.TrustedImage)
	}
}

// What the registry says of an image, and what it then hands over, are two
// answers.
func TestAnImageThatIsNotWhatItSaidIsAskedAbout(t *testing.T) {
	r := newImageRig(t, imageConfig, map[string]string{"remote": `{}`, "local": `{"mounts":["type=bind,source=/etc,target=/x"]}`})
	err := r.try(false)
	if !configtrust.IsRequired(err) || !strings.Contains(err.Error(), `"/etc"`) {
		t.Fatal(err)
	}
	if r.said("pulled") == "" || strings.Contains(r.said("cli"), "up") || r.project(t).TrustedImage != "" {
		t.Fatal("it did not stop at the image")
	}
	if err = r.try(true); configtrust.IsRequired(err) || r.project(t).TrustedImage == "" {
		t.Fatal(err)
	}
}

func TestAnImageNobodyCanDescribeIsAskedAbout(t *testing.T) {
	r := newImageRig(t, imageConfig, map[string]string{"local": `{"remoteUser":"node"}`})
	if err := r.try(false); !configtrust.IsRequired(err) || !strings.Contains(err.Error(), "cannot tell what the image adds") || r.said("pulled") != "" {
		t.Fatal(err, r.said("pulled"))
	}
	// Once it is here it can be told, and there was nothing to it.
	if err := r.try(true); err == nil || configtrust.IsRequired(err) {
		t.Fatal(err)
	}
	if err := r.try(false); configtrust.IsRequired(err) {
		t.Fatal("asked again:", err)
	}
	// A yes to not knowing is none to what it turns out to be.
	r = newImageRig(t, imageConfig, map[string]string{"local": `{"privileged":true}`})
	if err := r.try(true); !configtrust.IsRequired(err) || !strings.Contains(err.Error(), `"/image/privileged"`) {
		t.Fatal(err)
	}
}

// Starting the container there is reads no image, which may be gone or behind a
// registry that is out of reach.
func TestAStartedContainerIsNotAskedAboutItsImage(t *testing.T) {
	r := newStartRig(t, "")
	if err := r.try(false); err != nil || r.runs() != 1 {
		t.Fatal(err, r.runs())
	}
}

func TestWhereTheImageComesFrom(t *testing.T) {
	for name, c := range map[string]struct {
		config, compose, want string
	}{
		"Dockerfile": {`{"build":{"dockerfile":"Dockerfile","context":"..","args":{"A":"b"},"target":"dev","options":["--x"]}}`, "", `/build {"build":{"args":{"A":"b"},"context":"WS","dockerfile":"WS/.devcontainer/Dockerfile","target":"dev"}}`},
		"old names":  {`{"dockerFile":"Dockerfile","context":".."}`, "", `/build {"build":{"context":"WS","dockerfile":"WS/.devcontainer/Dockerfile"}}`},
		"both":       {`{"image":"a","build":{"dockerfile":"Dockerfile"}}`, "", `/image {"image":"a"} /build {"build":{"dockerfile":"WS/.devcontainer/Dockerfile"}}`},
		"service":    {`{"service":"dev","dockerComposeFile":"c.yaml"}`, "services: {dev: {image: '${X:-a}'}, other: {image: b}}", `/services/dev/image {"image":"a"}`},
		"built":      {`{"service":"dev","dockerComposeFile":"c.yaml"}`, "services: {dev: {image: a, build: {context: .., args: [A=b]}}}", `/services/dev/build {"build":{"args":{"A":"b"},"context":"WS","dockerfile":"WS/Dockerfile"}}`},
		"inline":     {`{"service":"dev","dockerComposeFile":"c.yaml"}`, "services: {dev: {build: {context: ., dockerfile_inline: FROM a}}}", `/services/dev/build {}`},
		"no service": {`{"service":"dev","dockerComposeFile":"c.yaml"}`, "services: {}", `/service {}`},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAccessProject(t, map[string]string{"devcontainer.json": c.config, "Dockerfile": "FROM a"})
			if c.compose != "" {
				f.write(t, "c.yaml", c.compose)
			}
			var got []string
			for _, v := range imageSources(f.render(t).trust) {
				b, err := trustDocument(v.at+" ", v.config)
				if err != nil {
					t.Fatal(err)
				}
				got = append(got, strings.ReplaceAll(string(b), f.p.Workspace, "WS"))
			}
			if v := strings.Join(got, " "); v != c.want {
				t.Fatalf("got  %s\nwant %s", v, c.want)
			}
		})
	}
}

// cxz's own default, and one the installation's owner set, are not a project's
// to be asked about.
func TestTheDefaultImageIsNotAskedAbout(t *testing.T) {
	r := newImageRig(t, imageConfig, nil)
	p := r.project(t)
	if err := os.Remove(p.Config); err != nil {
		t.Fatal(err)
	}
	p.Config = ""
	if err := r.save(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if err := r.try(false); err == nil || configtrust.IsRequired(err) || strings.Contains(r.said("cli"), "read-configuration") {
		t.Fatal(err, r.said("cli"))
	}
}

// What an image mounts is judged as what a configuration mounts: the files of a
// project that is under /dev are the project's, and no device.
func TestAnImageMayMountTheFilesOfAProjectUnderDev(t *testing.T) {
	if _, err := os.Stat("/dev/shm"); err != nil {
		t.Skip(err)
	}
	t.Setenv("TMPDIR", "/dev/shm")
	r := newImageRig(t, imageConfig, nil)
	work := r.project(t).Workspace
	if !strings.HasPrefix(work, "/dev/shm/") {
		t.Fatal(work)
	}
	for device, want := range map[string]string{
		work + "/data": "",
		work + "/../x": "gives access to a device of the host",
		"/dev/sda1":    "gives access to a device of the host",
	} {
		b, err := json.Marshal(map[string]any{"mounts": []string{"type=volume,source=v,target=/v,volume-opt=type=none,volume-opt=o=bind,volume-opt=device=" + device}})
		if err != nil {
			t.Fatal(err)
		}
		r.put(t, "local", string(b))
		r.put(t, "remote", string(b))
		err = r.CheckContainer(t.Context(), &api.ProjectRequest{Workspace: r.id})
		if want == "" && configtrust.IsRequired(err) || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v", device, err)
		}
	}
}
