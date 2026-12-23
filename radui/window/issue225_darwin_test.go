package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// TestIssue225KeyAfterDialogE2E checks that the window that had the
// keyboard has it again after a Save or Open panel and after a sheet,
// without a click, and that keyBack takes it from no other window.
func TestIssue225KeyAfterDialogE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "issue 225", Width: 400, Height: 300})
		if err != nil {
			t.Error(err)
			return
		}
		pump(a, 300*time.Millisecond)
		if !w.Focused() {
			t.Log("the window did not become key (another app kept focus); nothing to check")
			return
		}
		nsapp := darwin.Class("NSApplication").Send("sharedApplication")
		modes := darwin.Class("NSArray").Send("arrayWithObject:", darwin.Global("NSModalPanelRunLoopMode"))
		check := func(what string, w *Window, mode FileDialogMode) {
			nsapp.Send("performSelector:withObject:afterDelay:inModes:", darwin.Sel("abortModal"), darwin.ID(0), 1.0, modes)
			w.ShowFileDialog(FileDialog{Mode: mode, Title: "radui test: cancelled automatically"})
			if ev, ok := find[FileDialogEvent](pump(a, 500*time.Millisecond)); !ok || ev.Err != ErrDialogCancelled {
				t.Errorf("%s: %+v, %v", what, ev, ok)
			}
			if !nsapp.SendBool("isActive") {
				t.Logf("%s: another app took the focus; not checked", what)
				return
			}
			key, own := nsapp.Send("keyWindow"), w.be.(*cocoaWindow).win
			if key != own || !w.Focused() {
				t.Errorf("%s: the key window is %#x, want %#x; focused %v", what, key, own, w.Focused())
			}
			// As the user's keys go, to whatever window has the keyboard.
			const codeA = 0
			n := int(key.SendUint("windowNumber"))
			postKey(n, true, codeA, 0, "a")
			postKey(n, false, codeA, 0, "a")
			if e, ok := find[KeyEvent](pump(a, 200*time.Millisecond)); !ok || e.Window != w || e.Key != KeyA {
				t.Errorf("%s: a key after it: %+v, %v", what, e, ok)
			}
		}
		check("save panel", w, SaveFile)
		check("open panel", w, OpenFile)

		d, err := a.NewWindow(Options{Title: "issue 225 dialog", Width: 200, Height: 150, Owner: w, Modal: true})
		if err != nil {
			t.Error(err)
			return
		}
		pump(a, 300*time.Millisecond)
		check("save panel from a dialog", d, SaveFile)

		// A sheet on the dialog, such as the print panel.
		dn := d.be.(*cocoaWindow).win
		rect := darwin.Rect{Size: darwin.Size{W: 150, H: 80}}
		sheet := darwin.Class("NSWindow").Send("alloc").Send("initWithContentRect:styleMask:backing:defer:", rect, uint64(1), uint64(2), false)
		sheet.Send("setReleasedWhenClosed:", false)
		defer sheet.Release()
		dn.Send("beginSheet:completionHandler:", sheet, uintptr(0))
		pump(a, 700*time.Millisecond)
		if dn.Send("attachedSheet") != sheet {
			t.Error("the dialog has no sheet")
		}
		dn.Send("endSheet:", sheet)
		sheet.Send("orderOut:", darwin.ID(0))
		pump(a, 700*time.Millisecond)
		if nsapp.SendBool("isActive") && (nsapp.Send("keyWindow") != dn || !d.Focused()) {
			t.Errorf("after a sheet: the key window is %#x, want %#x; focused %v", nsapp.Send("keyWindow"), dn, d.Focused())
		}

		// The dialog has the keyboard: its owner does not take it.
		a.be.(*cocoaBackend).keyBack(w.be.(*cocoaWindow).win)
		if pump(a, 100*time.Millisecond); nsapp.SendBool("isActive") && !d.Focused() {
			t.Error("keyBack took the keyboard from the window that had it")
		}
	})
}
