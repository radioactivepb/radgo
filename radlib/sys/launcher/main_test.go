package launcher

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// TestMain cuts the tests off from the user's desktop session: no
// session bus, no display. Tests that need a bus start their own with
// testutil.StartBus.
func TestMain(m *testing.M) { testutil.IsolatedMain(m) }
