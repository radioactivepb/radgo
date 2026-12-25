package launcher

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// mainThread, set by the macOS live test, runs the tests in place of
// TestMain, to keep the main thread free for the calls AppKit wants
// there. It isolates them as TestMain does.
var mainThread func(*testing.M)

// TestMain cuts the tests off from the user's desktop session: no
// session bus, no display. Tests that need a bus start their own with
// testutil.StartBus.
func TestMain(m *testing.M) {
	if mainThread != nil {
		mainThread(m)
		return
	}
	testutil.IsolatedMain(m)
}
