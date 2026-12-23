//go:build darwin

package window

import (
	"testing"
	"time"
)

func TestReopenFromCall(t *testing.T) {
	if e := reopenFromCall([8]uintptr{3: 1}); !e.Visible {
		t.Error("visible windows not reported")
	}
	if e := reopenFromCall([8]uintptr{3: 0x100}); e.Visible {
		t.Error("BOOL read past its byte")
	}
}

// TestKeepRunningReopenE2E sends NSApp's delegate the reopen message
// AppKit sends on a Dock click, with no window open, and chooses Quit
// in the app menu: the loop keeps running (SetKeepRunning) and gets a
// ReopenEvent and a QuitEvent.
func TestKeepRunningReopenE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		a.SetKeepRunning(true)
		w, err := a.NewWindow(Options{Title: "radui reopen e2e", Width: 200, Height: 120})
		if err != nil {
			t.Error(err)
			return
		}
		pump(a, 200*time.Millisecond)
		w.Close()
		pump(a, 100*time.Millisecond)
		if !a.Running() {
			t.Error("not running with no window and SetKeepRunning")
		}
		b := a.be.(*cocoaBackend)
		del := b.nsapp.Send("delegate")
		if del == 0 || del != b.delegate.obj {
			t.Error("no app delegate")
			return
		}
		if !del.SendBool("applicationShouldHandleReopen:hasVisibleWindows:", b.nsapp, false) {
			t.Error("reopen answered NO")
		}
		if e, ok := find[ReopenEvent](pump(a, 200*time.Millisecond)); !ok || e.Visible {
			t.Errorf("reopen: %+v, %v", e, ok)
		}
		appMenu := b.nsapp.Send("mainMenu").Send("itemAtIndex:", 0).Send("submenu")
		appMenu.Send("performActionForItemAtIndex:", appMenu.SendUint("numberOfItems")-1)
		if _, ok := find[QuitEvent](pump(a, 200*time.Millisecond)); !ok {
			t.Error("no QuitEvent from the app menu's Quit with no window")
		}
		a.SetKeepRunning(false)
		if a.Running() {
			t.Error("running with no window")
		}
	})
}
