package workspace

import (
	"os"
	"testing"
)

// A pod's commands go through this program's own binary; see [kube.Command]. In
// a test that is the test binary, which would take "_kube-exec" for nothing and
// run every test again, in a process that outlives this one.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "_kube-exec" {
		os.Stderr.WriteString("a test has no pod\n")
		os.Exit(1)
	}
	os.Exit(m.Run())
}
