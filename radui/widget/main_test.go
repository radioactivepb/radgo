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

// TestMainPinsLocale: IsolatedMain gave the tests an English locale
// whatever the developer's environment says.
func TestMainPinsLocale(t *testing.T) {
	r, _ := newTestRoot(t, 100, 100, NewLabel("x"))
	if l := r.Locale().String(); l != "en-US" {
		t.Errorf("locale %s", l)
	}
	if c := r.Strings().Cancel; c != "Cancel" {
		t.Errorf("text %q", c)
	}
}
