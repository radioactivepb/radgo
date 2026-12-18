package widget

import (
	"os"
	"testing"

	"git.radon.win/radon/radui-go/v2/internal/testutil"
)

// TestMain cuts the tests off from the desktop session (#102): no
// session or system bus, display, accessibility bus or IBus daemon of
// the user's is reachable, and tests that need a bus start their own
// with testutil.StartBus. The locale is pinned to en_US, since a Root
// shows built-in text in its locale (#268) and the tests expect
// English; tests that need another locale call SetLocale.
func TestMain(m *testing.M) {
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LC_TIME", "LC_NUMERIC"} {
		os.Unsetenv(k)
	}
	os.Setenv("LANG", "en_US.UTF-8")
	testutil.IsolatedMain(m)
}
