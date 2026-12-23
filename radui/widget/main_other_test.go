//go:build !darwin

package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/internal/testutil"
)

// TestMain cuts the tests off from the desktop session (#102): no
// session or system bus, display, accessibility bus or IBus daemon of
// the user's is reachable, and tests that need a bus start their own
// with testutil.StartBus. IsolatedMain also pins the locale to en_US,
// since a Root shows built-in text in its locale (#268) and the tests
// expect English; tests that need another locale call SetLocale.
func TestMain(m *testing.M) { testutil.IsolatedMain(m) }

// onMain runs f. On macOS it does so on the main thread.
func onMain(t *testing.T, f func(t testing.TB)) {
	t.Helper()
	f(t)
}
