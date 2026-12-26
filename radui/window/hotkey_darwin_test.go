package window

import (
	"context"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/hotkey"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// postChord presses and releases a key with all four modifiers, as the
// keyboard would: whatever program is in front gets it, unless it is a
// global shortcut. It lets go of the modifiers at the end: macOS keeps those
// of the last key event posted, and puts them on every mouse event that a
// test of any program makes later, which turns a click into a Control-click.
func postChord(t *testing.T, code uint16) {
	// Shift, Control, Option, Command, and Fn, which a keyboard sends with
	// a function key: without it macOS takes F19 for no shortcut.
	const flags = 0x20000 | 0x40000 | 0x80000 | 0x100000 | 0x800000
	post := func(code uint16, down, flags uintptr) {
		var f ffi.Frame
		f.Int(0).Int(uintptr(code)).Int(down)
		if err := f.Call(darwin.Func("CGEventCreateKeyboardEvent")); err != nil || f.R0 == 0 {
			t.Fatal("no keyboard event:", err)
		}
		ev := f.R0
		ffi.Call(darwin.Func("CGEventSetFlags"), ev, flags)
		ffi.Call(darwin.Func("CGEventPost"), 0, ev) // kCGHIDEventTap
		darwin.CFRelease(ev)
		time.Sleep(50 * time.Millisecond)
	}
	post(code, 1, flags)
	post(code, 0, flags)
	for _, mod := range []uint16{0x38, 0x3B, 0x3A, 0x37} { // Shift, Control, Option, Command
		post(mod, 0, 0)
	}
}

// A global shortcut registered with sys/hotkey arrives while another
// program is in front, with nothing done for it but the app's own event
// loop (#596).
func TestCocoaHotkeyE2E(t *testing.T) {
	needE2E(t)
	testutil.NeedMouse(t) // the permission to post events
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "hotkey", Width: 300, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		defer w.Close()
		pump(a, 300*time.Millisecond)
		const f19 = 0x50
		hk, err := hotkey.Register(context.Background(), nil,
			hotkey.Hotkey{ID: "test", Keys: "Ctrl+Alt+Shift+Super+F19"})
		if err != nil {
			t.Error(err)
			return
		}
		defer hk.Close()
		nsapp := darwin.Class("NSApplication").Send("sharedApplication")
		nsapp.Send("hide:", darwin.ID(0))
		defer nsapp.Send("unhide:", darwin.ID(0))
		front := func() bool {
			app := darwin.Class("NSWorkspace").Send("sharedWorkspace").Send("frontmostApplication")
			return int(app.Send("processIdentifier")) == os.Getpid()
		}
		if _, away := pumpUntil(a, 3*time.Second, func([]Event) bool { return !front() }); !away {
			t.Log("this app stayed in front: only the loop's part is checked")
		}
		postChord(t, f19)
		var got []bool
		pumpUntil(a, 3*time.Second, func([]Event) bool {
			for {
				select {
				case e := <-hk.Events():
					if e.ID != "test" {
						t.Errorf("event %+v", e)
					}
					got = append(got, e.Pressed)
				default:
					return len(got) >= 2
				}
			}
		})
		if len(got) != 2 || !got[0] || got[1] {
			t.Errorf("events pressed=%v, want a press and a release", got)
		}
	})
}
