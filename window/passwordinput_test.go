package window

import (
	"strings"
	"testing"
)

// TestInputSourceMemo checks the rule behind macOS check 82 (#61):
// leaving a password field selects the input source from before it.
func TestInputSourceMemo(t *testing.T) {
	const ja, abc = "com.apple.inputmethod.Kotoeri.RomajiTyping.Japanese", "com.apple.keylayout.ABC"
	var m inputSourceMemo
	m.limit(ja)
	if got, ok := m.lift(abc, true); !ok || got != ja {
		t.Errorf("lift after the switch to ABC = %q, %v; want %q, true", got, ok, ja)
	}
	// Forgotten after one lift.
	if got, ok := m.lift(abc, true); ok {
		t.Errorf("second lift = %q, true; want nothing", got)
	}
	// Already a Roman source: nothing to do.
	m.limit(abc)
	if got, ok := m.lift(abc, true); ok {
		t.Errorf("lift with the source unchanged = %q, true", got)
	}
	// The source couldn't be read when the limit went on.
	m.limit("")
	if got, ok := m.lift(abc, true); ok {
		t.Errorf("lift with nothing recorded = %q, true", got)
	}
	// The window no longer has the keyboard (closed in the background,
	// or the field was left by clicking another window): the user may
	// have chosen another source there, so nothing is selected, and the
	// memo is still forgotten.
	m.limit(ja)
	if got, ok := m.lift(abc, false); ok {
		t.Errorf("lift without the keyboard = %q, true; want nothing", got)
	}
	if got, ok := m.lift(abc, true); ok {
		t.Errorf("lift after an unfocused lift = %q, true; want nothing (memo kept)", got)
	}
	// Never limited.
	var z inputSourceMemo
	if _, ok := z.lift(abc, true); ok {
		t.Error("zero memo restored a source")
	}
}

// TestIMEDebugTextPassword checks that RADUI_COCOA_DEBUG never prints the
// text of a password field (#81).
func TestIMEDebugTextPassword(t *testing.T) {
	const secret = "hunter2パス"
	got := imeDebugText(secret, "NSString", true)
	if strings.Contains(got, "hunter") || strings.Contains(got, "パス") {
		t.Errorf("password text printed: %q", got)
	}
	if !strings.Contains(got, "9") {
		t.Errorf("password debug text %q does not give the length 9", got)
	}
	if got := imeDebugText("にほん", "NSString", false); got != "にほん (NSString)" {
		t.Errorf("ordinary field: %q", got)
	}
}
