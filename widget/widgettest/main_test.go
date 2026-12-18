package widgettest_test

import (
	"testing"

	"git.radon.win/radon/radui-go/v2/internal/testutil"
)

// TestMain cuts the tests off from the desktop session (#102): no
// session or system bus, display, accessibility bus or IBus daemon of
// the user's is reachable.
func TestMain(m *testing.M) { testutil.IsolatedMain(m) }
