package tray

import (
	"testing"

	"git.radon.win/radon/radui-go/v2/internal/testutil"
)

// TestMain cuts the tests off from the desktop session (#102): no
// session bus, display or tray of the user's is reachable, and the
// tests that need a bus start their own with testutil.StartBus.
func TestMain(m *testing.M) { testutil.IsolatedMain(m) }
