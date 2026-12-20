//go:build !darwin

package window

import (
	"testing"

	"git.radon.win/radon/radgo/radui/internal/testutil"
)

// TestMain cuts the tests off from the desktop session (#102): no
// session or system bus, display, accessibility bus or IBus daemon of
// the user's is reachable, and tests that need a bus start their own
// with testutil.StartBus.
func TestMain(m *testing.M) { testutil.IsolatedMain(m) }
