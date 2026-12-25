//go:build linux

package window

import (
	"os/exec"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/x11"
)

// TestX11XKBE2E changes the layout with setxkbmap while the app runs and
// types on it through XTEST (Xvfb, RADUI_E2E=1 and DISPLAY set; -noreset
// keeps the layout between the programs):
//
//	Xvfb :99 -noreset & RADUI_E2E=1 DISPLAY=:99 go test -run X11XKB ./window
func TestX11XKBE2E(t *testing.T) {
	if why := x11.SkipE2E(); why != "" {
		t.Skip(why)
	}
	if _, err := exec.LookPath("setxkbmap"); err != nil {
		t.Skip("no setxkbmap")
	}
	setxkbmap := func(args ...string) {
		t.Helper()
		// -option "" first clears the options of the last layout.
		out, err := exec.Command("setxkbmap", append([]string{"-option", ""}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("setxkbmap %v: %v: %s", args, err, out)
		}
	}
	// The layout is put back as it was.
	query, err := exec.Command("setxkbmap", "-query").Output()
	if err != nil {
		t.Fatalf("setxkbmap -query: %v", err)
	}
	var before []string
	for line := range strings.SplitSeq(string(query), "\n") {
		name, val, _ := strings.Cut(line, ":")
		switch val = strings.TrimSpace(val); name {
		case "model", "layout", "variant":
			before = append(before, "-"+name, val)
		case "options":
			for o := range strings.SplitSeq(val, ",") {
				before = append(before, "-option", o)
			}
		}
	}
	t.Setenv("RADUI_BACKEND", "x11")
	setxkbmap("us")
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	defer setxkbmap(before...)
	xb := a.be.(*x11Backend)
	if xb.keys.xmap == nil {
		t.Skip("the X server has no XKB map")
	}
	ctl, err := x11.Dial()
	if err != nil {
		t.Fatal(err)
	}
	defer ctl.Close()
	if x, err := ctl.QueryExtension("XTEST"); err != nil || !x.Present {
		t.Skip("the X server has no XTEST extension to play the user")
	}
	w, err := a.NewWindow(Options{Title: "radui x11 xkb", Width: 200, Height: 150})
	if err != nil {
		t.Fatal(err)
	}
	var got []Event
	poll := func(d time.Duration) {
		for end := time.Now().Add(d); time.Now().Before(end); {
			for e := range a.PollTimeout(10 * time.Millisecond) {
				got = append(got, e)
			}
		}
	}
	poll(200 * time.Millisecond)
	ctl.SetInputFocus(uint32(w.Native()))
	ctl.Sync()
	poll(100 * time.Millisecond)

	// X keycodes of an evdev keyboard.
	const (
		kcQ, kcA, kc1, kcY         = 24, 38, 10, 29
		kcShift, kcNumLock         = 50, 77
		kcKP7, kcKP1, kcKPDecimal  = 79, 87, 91
		kcAltGr, kcRightCtrl       = 108, 105
		kcControl, kcKPMultiplyKey = 37, 63
	)
	fake := func(code uint8, kc uint8) {
		ctl.FakeInput(code, kc, 0, 0)
	}
	// press types kc with the modifier keys held and returns its
	// KeyEvent and the text typed.
	press := func(kc uint8, held ...uint8) (ev KeyEvent, text string) {
		t.Helper()
		for _, m := range held {
			fake(x11.EvKeyPress, m)
		}
		ctl.Sync()
		poll(30 * time.Millisecond)
		got = got[:0]
		fake(x11.EvKeyPress, kc)
		fake(x11.EvKeyRelease, kc)
		ctl.Sync()
		seen := false
		var text_ []string
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
			poll(20 * time.Millisecond)
			released := false
			for _, e := range got {
				if k, ok := e.(KeyEvent); ok && !k.Pressed && k.Code == uint32(kc)-8 {
					released = true
				}
			}
			if released {
				break
			}
		}
		for _, e := range got {
			switch e := e.(type) {
			case KeyEvent:
				if e.Pressed && e.Code == uint32(kc)-8 {
					ev, seen = e, true
				}
			case TextEvent:
				text_ = append(text_, e.Text)
			}
		}
		for i := len(held) - 1; i >= 0; i-- {
			fake(x11.EvKeyRelease, held[i])
		}
		ctl.Sync()
		poll(30 * time.Millisecond)
		if !seen {
			t.Fatalf("no press of keycode %d: %#v", kc, got)
		}
		return ev, strings.Join(text_, "")
	}
	typed := func(what string, want string, kc uint8, held ...uint8) KeyEvent {
		t.Helper()
		ev, text := press(kc, held...)
		if text != want {
			t.Errorf("%s: typed %q, want %q (modifiers %#x)", what, text, want, ev.Mods)
		}
		return ev
	}
	// layout sets a layout and waits for the app to have read it: probe
	// is what the key at kc types on it.
	layout := func(kc uint8, probe uint32, args ...string) {
		t.Helper()
		setxkbmap(args...)
		for end := time.Now().Add(5 * time.Second); xb.keys.lookup(kc, 0) != probe; {
			if time.Now().After(end) {
				t.Fatalf("setxkbmap %v: keycode %d still gives %#x, want %#x", args, kc, xb.keys.lookup(kc, 0), probe)
			}
			poll(20 * time.Millisecond)
		}
		poll(200 * time.Millisecond) // the rest of its events
	}
	// numLock turns Num Lock on or off.
	numLock := func(on bool) {
		t.Helper()
		if ev, _ := press(kcShift); (ev.Mods&ModNumLock != 0) != on {
			press(kcNumLock)
		}
		if ev, _ := press(kcShift); (ev.Mods&ModNumLock != 0) != on {
			t.Fatalf("Num Lock is not %v", on)
		}
	}
	// keypad types KP7, KP1 and the decimal key under every Num Lock and
	// Shift; want holds what each types with neither, Shift, Num Lock,
	// and both.
	keypad := func(name string, want map[uint8][4]string) {
		t.Helper()
		keys := map[uint8]Key{kcKP7: KeyKP7, kcKP1: KeyKP1, kcKPDecimal: KeyKPDecimal}
		for i, m := range []struct {
			num   bool
			shift bool
		}{{false, false}, {false, true}, {true, false}, {true, true}} {
			numLock(m.num)
			var held []uint8
			if m.shift {
				held = []uint8{kcShift}
			}
			for kc, w := range want {
				ev := typed(name+" keypad", w[i], kc, held...)
				if ev.Key != keys[kc] {
					t.Errorf("%s: keycode %d, Num Lock %v, Shift %v: Key %v, want %v", name, kc, m.num, m.shift, ev.Key, keys[kc])
				}
			}
		}
		numLock(false)
	}
	// Since xkeyboard-config 2.48 only Num Lock makes a keypad key type;
	// before, Shift turned that round. The server has what is installed.
	numOnly := func() bool {
		t.Helper()
		m, err := xb.c.GetXKBMap()
		if err != nil {
			t.Fatal(err)
		}
		ty := m.Types[m.Keys[kcKP7].Types[0]]
		const both = 1<<0 | 1<<4 // Shift and Mod2, Num Lock
		for _, e := range ty.Entries {
			if e.Mods == ty.Mods&both {
				return e.Level == 1
			}
		}
		return false
	}
	newTypes := numOnly()
	t.Logf("only Num Lock makes the keypad type: %v", newTypes)
	// XKB's type KEYPAD: Num Lock types, Shift turns that off.
	plainKeypad := func(sep string) map[uint8][4]string {
		if newTypes {
			return map[uint8][4]string{
				kcKP7: {"", "", "7", "7"}, kcKP1: {"", "", "1", "1"}, kcKPDecimal: {"", "", sep, sep}}
		}
		return map[uint8][4]string{
			kcKP7: {"", "", "7", ""}, kcKP1: {"", "", "1", ""}, kcKPDecimal: {"", "", sep, ""}}
	}

	layout(kcQ, 'q', "us")
	typed("us q", "q", kcQ)
	typed("us Shift+q", "Q", kcQ, kcShift)
	typed("us 1", "1", kc1)
	typed("us Shift+1", "!", kc1, kcShift)
	typed("us Ctrl+q", "", kcQ, kcControl)
	typed("us Ctrl+KP*", "", kcKPMultiplyKey, kcControl)
	keypad("us", plainKeypad("."))

	layout(kcY, 'z', "de")
	typed("de y", "z", kcY)
	typed("de AltGr+q", "@", kcQ, kcAltGr)
	keypad("de", plainKeypad(","))

	// FOUR_LEVEL_MIXED_KEYPAD: Num Lock or Shift types the digit (#353),
	// before xkeyboard-config 2.48.
	layout(kcQ, 'a', "fr", "oss")
	ev := typed("fr oss a", "a", kcQ)
	if ev.Key != KeyA || ev.Layout.Position != KeyQ {
		t.Errorf("fr oss a: %+v", ev)
	}
	typed("fr oss 1", "&", kc1)
	typed("fr oss Shift+1", "1", kc1, kcShift)
	ev = typed("fr oss AltGr+a", "æ", kcQ, kcAltGr)
	if want := (KeyLayout{Position: KeyQ, Plain: 'a', Shifted: 'A', Typed: 'æ'}); ev.Layout != want {
		t.Errorf("fr oss AltGr+a: %+v, want %+v", ev.Layout, want)
	}
	if newTypes = numOnly(); newTypes {
		keypad("fr oss", plainKeypad("."))
	} else {
		keypad("fr oss", map[uint8][4]string{
			kcKP7: {"", "7", "7", ""}, kcKP1: {"", "1", "1", ""}, kcKPDecimal: {"", ".", ".", ""}})
		ev = typed("fr oss Shift+KP7", "7", kcKP7, kcShift)
		if want := (KeyLayout{Position: KeyKP7, Shifted: '7', Typed: '7', Consumed: ModShift}); ev.Layout != want {
			t.Errorf("fr oss Shift+KP7: %+v, want %+v", ev.Layout, want)
		}
	}

	// Two groups; right Ctrl changes between them.
	layout(kcA, 'a', "us,ru", "-option", "grp:rctrl_toggle")
	typed("us,ru group 1", "q", kcQ)
	press(kcRightCtrl)
	ev = typed("us,ru group 2", "й", kcQ)
	if ev.Key != KeyQ || ev.Layout.Plain != 'й' || ev.Layout.Position != KeyQ {
		t.Errorf("us,ru group 2: %+v", ev)
	}
	typed("us,ru group 2 Shift", "Й", kcQ, kcShift)
	keypad("us,ru group 2", plainKeypad(",")) // ru's decimal key
	typed("us,ru still group 2", "ф", kcA)
	press(kcRightCtrl)
	typed("us,ru group 1 again", "a", kcA)
	keypad("us,ru group 1", plainKeypad("."))
}
