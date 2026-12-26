package workspace

import (
	"fmt"
	"os"
	"testing"
)

// A project's pod is reached by running this executable again, see
// kube.Command. Here that is the test binary, which would take the command for
// a run of every test, under the lock of the project that asked.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "_kube-exec" {
		fmt.Fprintln(os.Stderr, "a test has no pod")
		os.Exit(1)
	}
	os.Exit(m.Run())
}
