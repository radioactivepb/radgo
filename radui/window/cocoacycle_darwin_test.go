//go:build darwin

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

func TestIsCycleKey(t *testing.T) {
	const cmd, shift, option = darwin.FlagCommand, darwin.FlagShift, darwin.FlagOption
	for _, c := range []struct {
		code  uint16
		chars string
		flags uint64
		want  bool
	}{
		{0x32, "`", cmd, true},
		{0x32, "~", cmd | shift, true},
		{0x32, "<", cmd, true}, // a German keyboard's key there
		{0x0A, "`", cmd, true},
		{0x32, "`", 0, false},
		{0x32, "`", cmd | option, false},
		{0x00, "a", cmd, false},
	} {
		if got := isCycleKey(c.code, c.chars, c.flags); got != c.want {
			t.Errorf("isCycleKey(%#x, %q, %#x) = %v", c.code, c.chars, c.flags, got)
		}
	}
}

// postCommandGrave presses Command-` as a keyboard would, with Shift for
// the way back.
func postCommandGrave(shift bool) {
	post := func(code, down, flags uintptr) {
		var f ffi.Frame
		f.Int(0).Int(code).Int(down)
		f.Call(darwin.Func("CGEventCreateKeyboardEvent"))
		ffi.Call(darwin.Func("CGEventSetFlags"), f.R0, flags)
		ffi.Call(darwin.Func("CGEventPost"), 0, f.R0) // kCGHIDEventTap
		darwin.CFRelease(f.R0)
		time.Sleep(50 * time.Millisecond)
	}
	flags := uintptr(darwin.FlagCommand)
	post(0x37, 1, flags)
	if shift {
		flags |= darwin.FlagShift
		post(0x38, 1, flags)
	}
	post(0x32, 1, flags)
	post(0x32, 0, flags)
	if shift {
		post(0x38, 0, darwin.FlagCommand)
	}
	post(0x37, 0, 0)
}

// Command-` goes to the app's next window and back with Shift, except where
// the app has the key for itself (#600).
func TestCocoaCycleWindowsE2E(t *testing.T) {
	needE2E(t)
	testutil.NeedMouse(t) // the permission to post events
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		var wins []*Window
		open := func(title string) bool {
			w, err := a.NewWindow(Options{Title: title, Width: 300, Height: 200})
			if err != nil {
				t.Error(err)
				return false
			}
			wins = append(wins, w)
			pump(a, 300*time.Millisecond)
			return true
		}
		if !open("one") {
			return
		}
		nsapp := darwin.Class("NSApplication").Send("sharedApplication")
		front := func() darwin.ID { return nsapp.Send("keyWindow") }
		// press reports which window has the keyboard afterwards and
		// whether the app was given the key.
		press := func(shift bool) (darwin.ID, bool) {
			postCommandGrave(shift)
			got := false
			for _, e := range pump(a, 800*time.Millisecond) {
				if k, ok := e.(KeyEvent); ok && k.Pressed && k.Key == KeyGrave {
					got = true
				}
			}
			return front(), got
		}
		ns := func(i int) darwin.ID { return wins[i].be.(*cocoaWindow).win }
		if front() != ns(0) {
			t.Skip("the window did not get the keyboard: " + appState())
		}
		if w, got := press(false); w != ns(0) || !got {
			t.Errorf("with one window: the app got the key %v, want it to", got)
		}
		if !open("two") || !open("three") {
			return
		}
		w1, got := press(false)
		if w1 == ns(2) || got {
			t.Errorf("Command-`: the window stayed %v, the app got the key %v", w1 == ns(2), got)
		}
		w2, _ := press(false)
		if w2 == w1 || w2 == ns(2) {
			t.Error("Command-` again did not go to the third window")
		}
		if back, got := press(true); back != w1 || got {
			t.Errorf("Command-Shift-`: went back %v, the app got the key %v", back == w1, got)
		}
		menu := []MenuItem{{Label: "View", Submenu: []MenuItem{{Label: "Mine", ID: 1, Shortcut: Shortcut{Mods: ModSuper, Key: KeyGrave}}}}}
		for _, w := range wins {
			w.SetMenu(menu)
		}
		pump(a, 300*time.Millisecond)
		before := front()
		if w, got := press(false); w != before || !got {
			t.Errorf("with a menu item on the key: the window changed %v, the app got the key %v", w != before, got)
		}
	})
}
