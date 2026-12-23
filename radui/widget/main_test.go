package widget

import "testing"

// TestMainPinsLocale: TestMain gave the tests an English locale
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
