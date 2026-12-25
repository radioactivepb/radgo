package appctl_test

import (
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func TestMain(m *testing.M) {
	// The Windows tests run this binary as the program that is asked.
	if mode := os.Getenv("APPCTL_HELPER"); mode != "" {
		helper(mode)
		return
	}
	testutil.IsolatedMain(m)
}
