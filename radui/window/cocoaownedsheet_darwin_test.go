//go:build darwin

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// TestCocoaSheetE2E opens dialogs as sheets (Options.Sheet) and checks
// what AppKit sees: one sheet at a time on a window, at the next Poll,
// the next one when it goes, a sheet on a sheet, and none left when the
// owner hides or closes.
func TestCocoaSheetE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		owner, err := a.NewWindow(Options{Title: "owner", Width: 500, Height: 400})
		if err != nil {
			t.Error(err)
			return
		}
		sheet := func(name string, on *Window) *Window {
			w, err := a.NewWindow(Options{Title: name, Width: 240, Height: 120, Owner: on, Modal: true, Sheet: true})
			if err != nil {
				t.Error(err)
			}
			return w
		}
		ns := func(w *Window) darwin.ID { return w.be.(*cocoaWindow).win }
		// settle lets AppKit's sheet animations end.
		settle := func() { pump(a, 800*time.Millisecond) }
		// onIt checks that s is the sheet on w, or that w has none.
		onIt := func(what string, w, s *Window) {
			t.Helper()
			var want darwin.ID
			if s != nil {
				want = ns(s)
			}
			if got := ns(w).Send("attachedSheet"); got != want {
				t.Errorf("%s: attached sheet %#x, want %#x", what, got, want)
				return
			}
			if s != nil && (want.Send("sheetParent") != ns(w) || !want.SendBool("isVisible")) {
				t.Errorf("%s: the sheet's parent is %#x, visible %v", what,
					want.Send("sheetParent"), want.SendBool("isVisible"))
			}
		}
		settle()

		first := sheet("first", owner)
		if first == nil {
			return
		}
		if ns(first).SendBool("isVisible") {
			t.Error("the sheet is on the screen before the first Poll")
		}
		settle()
		onIt("first", owner, first)
		if ns(first).Send("parentWindow") != 0 {
			t.Error("the sheet is a child window too")
		}
		if ns(first).SendUint("styleMask")&(4|8) != 0 {
			t.Error("the sheet has a miniaturize button or a resize border")
		}
		if !ns(owner).Send("standardWindowButton:", int64(2)).SendBool("isEnabled") {
			t.Error("the owner's zoom button is off under a sheet")
		}
		if owner.sheet || owner.be.(*cocoaWindow).b.menus.sheet {
			t.Error("a dialog sheet is taken for a panel of macOS's")
		}
		if owner.modalBlocker() != first {
			t.Error("the sheet does not hold back its owner's input")
		}

		second := sheet("second", owner)
		settle()
		onIt("a second sheet waits", owner, first)
		if ns(second).SendBool("isVisible") {
			t.Error("a waiting sheet is on the screen")
		}
		second.Activate("") // a press on the owner does this
		settle()
		onIt("after Activate", owner, first)
		if ns(second).SendBool("isVisible") {
			t.Error("Activate put a waiting sheet on the screen")
		}

		// A sheet grows with its content, though the user cannot.
		if err := first.SetSize(260, 180); err != nil {
			t.Error(err)
		}
		settle()
		if w, h := first.Size(); w != 260 || h != 180 {
			t.Errorf("sheet %dx%d after SetSize, want 260x180", w, h)
		}
		if first.State().Maximized {
			t.Error("the sheet says it is maximized")
		}

		nested := sheet("nested", first)
		settle()
		onIt("a sheet on a sheet", first, nested)

		first.Close()
		if !nested.Closed() {
			t.Error("the sheet on a closed sheet is still open")
		}
		settle()
		onIt("the waiting one comes", owner, second)

		owner.Hide()
		settle()
		onIt("owner hidden", owner, nil)
		if ns(second).SendBool("isVisible") {
			t.Error("the sheet of a hidden window is on the screen")
		}
		owner.Show()
		settle()
		onIt("owner shown again", owner, second)

		second.Hide()
		settle()
		onIt("sheet hidden", owner, nil)
		second.Show()
		settle()
		onIt("sheet shown again", owner, second)

		second.Close()
		settle()
		onIt("closed", owner, nil)

		// Without Modal, Sheet means nothing.
		plain, err := a.NewWindow(Options{Width: 200, Height: 100, Owner: owner, Sheet: true})
		if err != nil {
			t.Error(err)
			return
		}
		settle()
		if ns(plain).Send("parentWindow") != ns(owner) || ns(plain).Send("sheetParent") != 0 {
			t.Error("a sheet without Modal is not an ordinary owned window")
		}
		plain.Close()

		last := sheet("last", owner)
		waiting := sheet("waiting", owner)
		settle()
		owner.Close()
		if !last.Closed() || !waiting.Closed() {
			t.Error("sheets open after their owner closed")
		}
		settle()
	})
}
