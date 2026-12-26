package workspace

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/configtrust"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/status"
)

// Every sentence a finding may begin with has a class, unless it says that cxz
// cannot tell. One that is added without shows as unknown, which this catches.
func TestEveryFindingHasAClass(t *testing.T) {
	seen := 0
	for _, file := range []string{"trust.go", "host_access.go", "host_access_compose.go", "host_access_kube.go", "host_command.go", "image_metadata.go"} {
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(parsed, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			name := ""
			switch f := call.Fun.(type) {
			case *ast.SelectorExpr:
				name = f.Sel.Name
			case *ast.Ident:
				name = f.Name
			}
			if name != "add" && name != "know" {
				return true
			}
			arg := call.Args[1]
			for {
				v, ok := arg.(*ast.BinaryExpr)
				if !ok {
					break
				}
				arg = v.X
			}
			lit, ok := arg.(*ast.BasicLit)
			if !ok {
				return true
			}
			what, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Fatal(err)
			}
			seen++
			unknown := strings.HasPrefix(what, "cannot tell") || strings.HasPrefix(what, "installs a feature")
			if got := findingClass("x:" + finding("/a: b", what)); (got == configtrust.Unknown) != unknown {
				t.Errorf("%s: %q is %q", file, what, got)
			}
			return true
		})
	}
	for _, does := range []string{doesMount, doesRead, doesBuild, doesWrite} {
		if got := findingClass(finding("", does+`: "/"`)); got != configtrust.Path {
			t.Errorf("%q is %q", does, got)
		}
	}
	if seen < 30 {
		t.Fatal("the sentences are elsewhere now:", seen)
	}
}

func TestClassesGoWithTheirLines(t *testing.T) {
	f := newAccessProject(t, map[string]string{"devcontainer.json": `{"image":"a","initializeCommand":"true","privileged":true,"mounts":["type=bind,source=/etc,target=/a","type=bind,source=/run/user/docker.sock,target=/b","type=volume,source=cxz-` + testOwner + `-state,target=/c"],"runArgs":["--ipc=host","--new-in-docker"]}`})
	err := f.render(t).trust.put(f.p, false)
	st := status.Convert(err)
	info := st.Details()[0].(*errdetails.ErrorInfo)
	lines := strings.Split(strings.TrimSuffix(strings.TrimPrefix(st.Message(), configtrust.Prefix), "\n"+configtrust.Suffix), "\n")
	classes := strings.Split(info.Metadata["classes"], ",")
	if len(lines) != len(classes) {
		t.Fatal(lines, classes)
	}
	for at, want := range map[string]string{`"/initializeCommand"`: "command", `"/privileged"`: "privilege", `"/mounts/0"`: "path", `"/mounts/1"`: "engine", `"/mounts/2"`: "data", `"/runArgs/0"`: "namespace", `"/runArgs/1"`: "unknown"} {
		found := false
		for i, line := range lines {
			if strings.Contains(line, "- "+at+": ") {
				found = true
				if classes[i] != want {
					t.Errorf("%s is %s", line, classes[i])
				}
			}
		}
		if !found {
			t.Errorf("%s is not among %q", at, lines)
		}
	}
}
