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
	if mode := os.Getenv("SERVICE_TEST_CHILD"); mode != "" {
		os.Exit(testChild(mode))
	}
	testutil.IsolatedMain(m)
}
