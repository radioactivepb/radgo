package service

import (
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// TestMain cuts the tests off from the user's desktop session (no session
// or system bus), and runs a child mode when a test re-executes the test
// binary.
func TestMain(m *testing.M) {
	// A logon task cannot set variables: the Windows task test says by an
	// argument that this is its service.
	if len(os.Args) == 3 && os.Args[1] == "e2e-task" {
		os.Exit(e2eTask(os.Args[2]))
	}
	switch mode := os.Getenv("SERVICE_TEST_CHILD"); mode {
	case "":
	case "service":
		os.Exit(e2eService())
	default:
		os.Exit(testChild(mode))
	}
	if os.Getenv("RADLIB_SERVICE_E2E") == "1" {
		// End-to-end tests talk to the real service manager; run them
		// alone, with -run E2E.
		os.Exit(m.Run())
	}
	testutil.IsolatedMain(m)
}
