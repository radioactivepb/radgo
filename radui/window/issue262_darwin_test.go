//go:build darwin

package window

import (
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/platform/darwin"
)

// TestIssue262ModalKeyStateE2E: a file panel opened from a shortcut runs
// AppKit's own loop, which takes the releases of the shortcut's keys.
// When the panel closes, the backend must hold no key or button down
// and its modifiers must be the system's, and the app must have got the
// releases before the FileDialogEvent (#262). The panel is cancelled by
// aborting the modal session after a second, as in
// TestCocoaFileDialogE2E. Run on a Mac with RADUI_E2E=1.
func TestIssue262ModalKeyStateE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "issue 262", Width: 300, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		w.Framebuffer().Clear(gfx.RGBA(255, 255, 255, 255))
		w.Present()
		pump(a, 300*time.Millisecond)
		b, cw := a.be.(*cocoaBackend), w.be.(*cocoaWindow)
		num := int(cw.win.SendUint("windowNumber"))
		const codeCommand, codeO = 0x37, 0x1F

		// Command-O as the user types it, when the window has the
		// keyboard; the key-up never comes (the panel takes it).
		if w.Focused() {
			postKey(num, true, codeO, darwin.FlagCommand, "o")
			evs := pump(a, 200*time.Millisecond)
			if k, ok := find[KeyEvent](evs); !ok || k.Key != KeyO || !k.Pressed || k.Mods&ModSuper == 0 {
				t.Logf("Command-O press: %+v, %v (events %v)", k, ok, evs)
			}
		} else {
			t.Log("window did not become key (another app kept focus); the held keys are set by hand")
		}
		// Make the state what a real Command-O with the left button
		// down leaves, whatever the synthesized events did.
		b.kbFocus = cw
		b.keysDown = []uint16{codeCommand, codeO}
		b.flags, b.mods = darwin.FlagCommand, ModSuper
		cw.held, cw.inContent = []Button{ButtonLeft}, true
		a.queue = nil

		nsapp := darwin.Class("NSApplication").Send("sharedApplication")
		modes := darwin.Class("NSArray").Send("arrayWithObject:", darwin.Global("NSModalPanelRunLoopMode"))
		nsapp.Send("performSelector:withObject:afterDelay:inModes:", darwin.Sel("abortModal"), darwin.ID(0), 1.0, modes)
		id := w.ShowFileDialog(FileDialog{Mode: OpenFile, Title: "radui test: cancelled automatically"})

		// Straight after the panel, before any Poll: pollState has not
		// run, so what is checked is what the panel's end did.
		system := modsFromFlags(darwin.Class("NSEvent").SendUint("modifierFlags"))
		if len(b.keysDown) != 0 || len(cw.held) != 0 || b.mods != system {
			t.Errorf("after the panel: keysDown %v, held %v, mods %v; want none, none, the system's %v", b.keysDown, cw.held, b.mods, system)
		}
		var got []string
		for _, e := range a.queue {
			switch e := e.(type) {
			case KeyEvent:
				if !e.Pressed && e.Code == codeO {
					got = append(got, "O up")
				} else if !e.Pressed && e.Code == codeCommand {
					got = append(got, "Command up")
				} else {
					got = append(got, "other key")
				}
			case ButtonEvent:
				if !e.Pressed && e.Button == ButtonLeft {
					got = append(got, "left up")
				} else {
					got = append(got, "other button")
				}
			case FileDialogEvent:
				if e.ID == id && e.Err == ErrDialogCancelled {
					got = append(got, "dialog")
				}
			}
		}
		if want := []string{"O up", "Command up", "left up", "dialog"}; !slices.Equal(got, want) {
			t.Errorf("events after the panel: %v, want %v (queue %v)", got, want, a.queue)
		}

		// The next click is a plain click, not a Command-click (unless
		// someone really holds a modifier).
		pump(a, 200*time.Millisecond)
		postMouse(num, evMouseMoved, 50, 150)
		postMouse(num, evLeftDown, 50, 150)
		postMouse(num, evLeftUp, 50, 150)
		for _, e := range findAll[ButtonEvent](pump(a, 200*time.Millisecond)) {
			if e.Mods&^system != 0 {
				t.Errorf("click after the panel carries %v, the system has %v", e.Mods, system)
			}
		}
		w.Close()
		pump(a, 100*time.Millisecond)
	})
}
