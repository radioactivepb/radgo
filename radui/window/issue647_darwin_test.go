//go:build darwin

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// TestIssue647StaleModifiersE2E: the lock screen takes the releases of
// Control-Command-Q, so the backend is left holding both. The next click,
// whose event says no modifier is down, must be a plain left click, and
// the app must get the releases before it (#647). Run on a Mac with
// RADUI_E2E=1.
func TestIssue647StaleModifiersE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "issue 647", Width: 300, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		w.Framebuffer().Clear(gfx.RGBA(255, 255, 255, 255))
		w.Present()
		pump(a, 300*time.Millisecond)
		b, cw := a.be.(*cocoaBackend), w.be.(*cocoaWindow)
		num := int(cw.win.SendUint("windowNumber"))
		const codeCommand, codeControl = 0x37, 0x3B

		b.kbFocus = cw
		b.keysDown = []uint16{codeControl, codeCommand}
		b.flags = darwin.FlagControl | darwin.FlagCommand
		b.mods = modsFromFlags(b.flags)
		a.queue = nil

		// Handled here, not posted: a Poll could move the key window
		// and drop the held keys for that.
		for _, typ := range []uint64{evLeftDown, evLeftUp} {
			b.handle(darwin.Class("NSEvent").Send("mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:",
				typ, darwin.Point{X: 150, Y: 100}, uint64(0), 0.0, num, darwin.ID(0), 0, 1, 1.0))
		}

		var released, presses, releases int
		for _, e := range a.queue {
			switch e := e.(type) {
			case KeyEvent:
				if !e.Pressed && e.lost && presses == 0 {
					released++
				}
			case ButtonEvent:
				if e.Button != ButtonLeft || e.Mods != 0 {
					t.Errorf("button event %+v, want the left button without modifiers", e)
				}
				if e.Pressed {
					presses++
				} else {
					releases++
				}
			}
		}
		if released != 2 || presses != 1 || releases != 1 || len(b.keysDown) != 0 {
			t.Errorf("%d keys released before the click, %d presses, %d releases, still held %v; want 2, 1, 1, none (events %+v)",
				released, presses, releases, b.keysDown, a.queue)
		}
	})
}
