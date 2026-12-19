package print

import (
	"testing"

	"git.radon.win/radon/radui-go/v2/internal/testutil"
)

// TestMain cuts the tests off from the desktop session (#102): the
// portal tests start their own bus with testutil.StartBus.
func TestMain(m *testing.M) { testutil.IsolatedMain(m) }
