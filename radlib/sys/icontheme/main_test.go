package icontheme

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// TestMain cuts the tests off from the user's desktop session: no
// session bus, no display. UserTheme asks the settings portal, which a
// test must never reach on the real session bus.
func TestMain(m *testing.M) { testutil.IsolatedMain(m) }
