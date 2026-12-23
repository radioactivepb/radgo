package screenshot

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// TestMain cuts the tests off from the user's desktop session: no
// session bus, no display. Tests start their own bus or fake X server.
func TestMain(m *testing.M) { testutil.IsolatedMain(m) }
