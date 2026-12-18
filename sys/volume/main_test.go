package volume

import (
	"testing"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// TestMain cuts the tests off from the user's desktop session: no
// session or system bus (#187). The UDisks2 tests start their own bus
// with testutil.StartBus.
func TestMain(m *testing.M) { testutil.IsolatedMain(m) }
