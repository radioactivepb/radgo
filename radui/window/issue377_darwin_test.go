//go:build darwin

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// TestIssue377KeyAfterCloseE2E: when the window with the keyboard is
// closed or hidden, the app's frontmost other window gets it, and keys go
// there.
func TestIssue377KeyAfterCloseE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		nsapp := darwin.Class("NSApplication").Send("sharedApplication")
		open := func(title string) *Window {
			w, err := a.NewWindow(Options{Title: title, Width: 300, Height: 200})
			if err != nil {
				t.Error(err)
				return nil
			}
			pump(a, 300*time.Millisecond)
			return w
		}
		first, second, third := open("issue 377 first"), open("issue 377 second"), open("issue 377 third")
		if first == nil || second == nil || third == nil {
			return
		}
		if !third.Focused() {
			t.Skip("the window did not become key: another app keeps the keyboard, or the runner's session is locked")
		}
		check := func(what string, w *Window) {
			evs := pump(a, 500*time.Millisecond)
			if !nsapp.SendBool("isActive") {
				t.Logf("%s: another app took the focus; not checked", what)
				return
			}
			key, own := nsapp.Send("keyWindow"), w.be.(*cocoaWindow).win
			if key != own || !w.Focused() {
				t.Errorf("%s: the key window is %#x, want %#x (%q); focused %v, events %+v", what, key, own, w.title, w.Focused(), evs)
				return
			}
			const codeA = 0
			n := int(key.SendUint("windowNumber"))
			postKey(n, true, codeA, 0, "a")
			postKey(n, false, codeA, 0, "a")
			if e, ok := find[KeyEvent](pump(a, 200*time.Millisecond)); !ok || e.Window != w || e.Key != KeyA {
				t.Errorf("%s: a key after it: %+v, %v", what, e, ok)
			}
		}
		third.Close()
		check("close", second)
		second.Hide()
		check("hide", first)
		second.Show()
		second.Activate("")
		pump(a, 300*time.Millisecond)
		second.Close()
		check("close after show", first)
	})
}
