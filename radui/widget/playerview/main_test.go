package playerview

import (
	"testing"

	"git.radon.win/radon/radgo/radui/internal/testutil"
)

// TestMain cuts the tests off from the desktop session (#102): no
// session or system bus, display, accessibility bus or IBus daemon of
// the user's is reachable, and the locale is pinned to en_US.
func TestMain(m *testing.M) { testutil.IsolatedMain(m) }
