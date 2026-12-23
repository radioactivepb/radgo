package install

import (
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// TestMain cuts the tests off from the user's desktop session: no
// session or system bus, no display (#187). Tests that need a bus start
// their own with testutil.StartBus.
func TestMain(m *testing.M) {
	// A copy that only sleeps until it is killed (TestHelperSleep) would
	// leave IsolatedMain's folder behind. It has its parent's environment.
	if os.Getenv("RADLIB_INSTALL_SLEEP") == "1" {
		os.Exit(m.Run())
	}
	testutil.IsolatedMain(m)
}
