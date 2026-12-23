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

// fakeTIS is a stand-in for macOS Text Input Sources as #61 needs it:
// while secure event input is on or the Roman-only limit is set, only
// Roman sources can be selected, and setting the limit switches a
// non-Roman source to ABC. Lifting the limit selects nothing by itself.
type fakeTIS struct {
	sel     string
	limited bool
	secure  bool
	wantSec bool // what updateSecure applies: the new spec's wish
	key     bool
	log     []string
	revert  string // if set, the system switches to it after the next select
}

const (
	tisJA  = "com.apple.inputmethod.Kotoeri.RomajiTyping.Japanese"
	tisABC = "com.apple.keylayout.ABC"
)

func (f *fakeTIS) roman(id string) bool { return id == tisABC }
func (f *fakeTIS) current() string      { return f.sel }
func (f *fakeTIS) focused() bool        { return f.key }
func (f *fakeTIS) selectSource(id string) {
	f.log = append(f.log, "select "+id)
	if (f.secure || f.limited) && !f.roman(id) {
		return // refused, as the system does in a secure, Roman-only state
	}
	f.sel = id
	if f.revert != "" {
		f.sel, f.revert = f.revert, ""
	}
}
func (f *fakeTIS) romanOnly(on bool) {
	f.log = append(f.log, "romanOnly "+strings.Repeat("on", b2i(on))+strings.Repeat("off", b2i(!on)))
	f.limited = on
	if on && !f.roman(f.sel) {
		f.sel = tisABC
	}
}
func (f *fakeTIS) updateSecure() {
	f.log = append(f.log, "secure")
	f.secure = f.wantSec
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// TestPasswordInputSourceRestore checks Mac smoke M5 (#61): leaving the
// password field selects Japanese again. The restore must come after
// secure event input is released; selected before that, the system
// refuses the input method and the user stays on ABC.
func TestPasswordInputSourceRestore(t *testing.T) {
	f := &fakeTIS{sel: tisJA, key: true}
	var m inputSourceMemo
	enter := func() { f.wantSec = true; m.passwordChanged(f, true) }
	leave := func() { f.wantSec = false; m.passwordChanged(f, false) }

	enter()
	if f.sel != tisABC || !f.secure || !f.limited {
		t.Fatalf("in the password field: source %s secure %v limited %v", f.sel, f.secure, f.limited)
	}
	leave()
	if f.sel != tisJA {
		t.Fatalf("after leaving: source %s, want %s (calls %v)", f.sel, tisJA, f.log)
	}
	if f.secure || f.limited {
		t.Fatalf("after leaving: secure %v limited %v", f.secure, f.limited)
	}
	m.poll(f) // nothing switched away since: no second select
	if n := strings.Count(strings.Join(f.log, "\n"), "select "); n != 1 {
		t.Errorf("%d selects, want 1: %v", n, f.log)
	}

	// The system switches back to ABC after the select returns: the
	// next poll selects Japanese once more, and only once.
	enter()
	f.revert = tisABC
	leave()
	if f.sel != tisABC {
		t.Fatalf("fake revert did not happen: %s", f.sel)
	}
	m.poll(f)
	if f.sel != tisJA {
		t.Errorf("after the recheck: %s, want %s", f.sel, tisJA)
	}
	f.sel = tisABC // the user picks ABC by hand
	m.poll(f)
	if f.sel != tisABC {
		t.Errorf("a second poll overrode the user's choice: %s", f.sel)
	}

	// Leaving and entering again before the recheck keeps Japanese as
	// the source to come back to.
	f.sel = tisJA
	enter()
	f.revert = tisABC
	leave() // system went back to ABC; recheck pending
	enter() // Tab straight back into the password field
	leave()
	if f.sel != tisJA {
		t.Errorf("leave, enter, leave: %s, want %s", f.sel, tisJA)
	}

	// Leaving while the window doesn't have the keyboard selects nothing.
	f.sel = tisJA
	enter()
	f.key = false
	leave()
	if f.sel != tisABC {
		t.Errorf("unfocused leave selected %s", f.sel)
	}
	m.poll(f)
	if f.sel != tisABC {
		t.Errorf("unfocused poll selected %s", f.sel)
	}
}

// The input method is attached only while a field that is not a
// password field has text input on; repeated calls for the same field
// (caret moves) change nothing (#50, #159).
func TestIMEGate(t *testing.T) {
	var g imeGate
	steps := []struct {
		spec        *TextInputSpec
		on, changed bool
	}{
		{nil, false, false}, // a new window starts detached
		{&TextInputSpec{}, true, true},
		{&TextInputSpec{Cursor: 2}, true, false},
		{&TextInputSpec{Password: true}, false, true},
		{&TextInputSpec{Password: true, Cursor: 3}, false, false},
		{nil, false, false},
		{&TextInputSpec{}, true, true},
		{nil, false, true},
		{&TextInputSpec{Password: true}, false, false},
		{&TextInputSpec{}, true, true},
	}
	for i, s := range steps {
		on, changed := g.set(s.spec)
		if on != s.on || changed != s.changed {
			t.Errorf("step %d: set(%+v) = %v, %v; want %v, %v", i, s.spec, on, changed, s.on, s.changed)
		}
	}
}
