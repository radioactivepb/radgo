package launcher

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// testMain runs the tests. The macOS live test replaces it, to keep the
// main thread free for the calls AppKit wants there.
var testMain = testutil.IsolatedMain

// TestMain cuts the tests off from the user's desktop session: no
// session bus, no display. Tests that need a bus start their own with
// testutil.StartBus.
func TestMain(m *testing.M) { testMain(m) }
