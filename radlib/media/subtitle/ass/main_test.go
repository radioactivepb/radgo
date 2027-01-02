package ass

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// TestMain cuts the tests off from the user's desktop session, which the
// search for the system's fonts could reach.
func TestMain(m *testing.M) { testutil.IsolatedMain(m) }
