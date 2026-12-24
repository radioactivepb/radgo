package window

import (
	"errors"
	"reflect"
	"testing"
)

// pollAll returns the events Poll hands out now.
func pollAll(a *App) []Event {
	var evs []Event
	for e := range a.PollTimeout(0) {
		evs = append(evs, e)
	}
	return evs
}

func TestOwnerChecks(t *testing.T) {
	a, _ := newFakeApp()
	owner, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	d, err := a.NewWindow(Options{Owner: owner, Modal: true})
	if err != nil {
		t.Fatal(err)
	}
	if d.Owner() != owner || !d.Modal() || d.Parent() != nil || d.Toplevel() != d {
		t.Errorf("Owner %p Modal %v Parent %p Toplevel %p", d.Owner(), d.Modal(), d.Parent(), d.Toplevel())
	}
	if owner.Owner() != nil || owner.Modal() {
		t.Error("an ordinary window has an owner or is modal")
	}
	plain, _ := a.NewWindow(Options{Modal: true})
	if plain.Modal() {
		t.Error("Modal without Owner is not ignored")
	}

	popup, err := owner.NewPopup(PopupOptions{Width: 10, Height: 10})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := newFakeApp()
	other, _ := b.NewWindow(Options{})
	hidden, _ := a.NewWindow(Options{})
	hidden.Hide()
	closed, _ := a.NewWindow(Options{})
	closed.Close()
	for name, ow := range map[string]*Window{"popup": popup, "other app": other, "hidden": hidden, "closed": closed} {
		n := len(a.windows)
		if w, err := a.NewWindow(Options{Owner: ow}); !errors.Is(err, ErrBadOwner) || w != nil {
			t.Errorf("%s owner: %v, %v; want ErrBadOwner", name, w, err)
		}
		if len(a.windows) != n {
			t.Errorf("%s owner: a window was added", name)
		}
	}
}

func TestOwnedCloseWithOwner(t *testing.T) {
	a, _ := newFakeApp()
	owner, _ := a.NewWindow(Options{})
	d1, _ := a.NewWindow(Options{Owner: owner})
	d2, _ := a.NewWindow(Options{Owner: owner, Modal: true})
	nested, _ := a.NewWindow(Options{Owner: d2, Modal: true})
	d1.Close()
	if len(owner.owned) != 1 || owner.owned[0] != d2 || len(d2.owned) != 1 {
		t.Errorf("owned after closing d1: %v", owner.owned)
	}
	owner.Close()
	for _, w := range []*Window{d2, nested} {
		if !w.Closed() || !w.be.(*fakeWindow).closed {
			t.Errorf("%p not closed with its owner", w)
		}
	}
	if len(a.windows) != 0 || a.Running() {
		t.Errorf("windows left: %v", a.windows)
	}
	for _, e := range pollAll(a) {
		if _, ok := e.(CloseEvent); ok {
			t.Errorf("CloseEvent for %p", e.Target())
		}
	}
}

func TestOwnedHideShowWithOwner(t *testing.T) {
	a, _ := newFakeApp()
	owner, _ := a.NewWindow(Options{})
	d, _ := a.NewWindow(Options{Owner: owner, Modal: true})
	byApp, _ := a.NewWindow(Options{Owner: owner})
	byApp.Hide()
	owner.Hide()
	if d.Visible() || owner.Visible() {
		t.Fatal("owned window still visible after its owner's Hide")
	}
	if got := d.be.(*fakeWindow).shown; len(got) != 1 || got[0] {
		t.Errorf("dialog hide/show calls %v, want [false]", got)
	}
	// Show and Activate on the owned window wait for the owner.
	d.Show()
	if d.Visible() || d.Activate("") {
		t.Error("owned window shown while its owner is hidden")
	}
	owner.Show()
	if !d.Visible() {
		t.Error("owned window not shown with its owner")
	}
	if got := d.be.(*fakeWindow).shown; len(got) != 2 || !got[1] {
		t.Errorf("dialog hide/show calls %v, want [false true]", got)
	}
	if byApp.Visible() {
		t.Error("a window the app hid came back with its owner")
	}

	// Hidden with its owner, then hidden by the app: it stays hidden.
	owner.Hide()
	d.Hide()
	owner.Show()
	if d.Visible() {
		t.Error("a window the app hid while its owner was hidden came back with it")
	}
}

// TestModalHeldInputForgotten checks that presses whose ends will not
// come (the window hid, the focus left) are forgotten, so
// they do not let input past a modal window later.
func TestModalHeldInputForgotten(t *testing.T) {
	a, _ := newFakeApp()
	owner, _ := a.NewWindow(Options{})
	a.push(ButtonEvent{Window: owner, Button: ButtonLeft, Pressed: true})
	a.push(KeyEvent{Window: owner, Code: 5, Pressed: true})
	pollAll(a)
	owner.Hide()
	owner.Show()
	a.push(KeyEvent{Window: owner, Code: 6, Pressed: true})
	pollAll(a)
	a.push(FocusEvent{Window: owner})
	pollAll(a)
	if h := owner.held; h.buttons != 0 || len(h.keys) != 0 || len(h.touches) != 0 || h.pen || h.gesture {
		t.Errorf("held input remembered: %+v", owner.held)
	}
	if _, err := a.NewWindow(Options{Owner: owner, Modal: true}); err != nil {
		t.Fatal(err)
	}
	a.push(PointerEvent{Window: owner, Kind: PointerMove})
	a.push(ButtonEvent{Window: owner, Button: ButtonLeft})
	a.push(KeyEvent{Window: owner, Code: 5})
	if got := pollAll(a); len(got) != 0 {
		t.Errorf("got %#v, want everything held back", got)
	}
}

// TestModalIMECommit checks that a composition shown to the app before
// a modal window opened still ends (X11 commits it when the owner loses
// the focus), while its updates and new compositions are held back
// (hunt C-2).
func TestModalIMECommit(t *testing.T) {
	a, _ := newFakeApp()
	owner, _ := a.NewWindow(Options{})
	a.push(IMEEvent{Window: owner, Preedit: "ka", CursorBegin: 2, CursorEnd: 2})
	if n := len(pollAll(a)); n != 1 {
		t.Fatalf("before the dialog: %d events, want 1", n)
	}
	if _, err := a.NewWindow(Options{Owner: owner, Modal: true}); err != nil {
		t.Fatal(err)
	}
	commit := IMEEvent{Window: owner, Commit: "か", CursorBegin: -1, CursorEnd: -1}
	a.push(IMEEvent{Window: owner, Preedit: "kan", CursorBegin: 3, CursorEnd: 3}) // an update: held
	a.push(commit)                                                                // the end: passes
	a.push(IMEEvent{Window: owner, Commit: "x"})                                  // no composition shown: held
	a.push(IMEEvent{Window: owner, Preedit: "s"})                                 // a new one: held
	a.push(IMEEvent{Window: owner})                                               // its end: held
	got := pollAll(a)
	if len(got) != 1 || !reflect.DeepEqual(got[0], commit) {
		t.Errorf("got %#v, want only %#v", got, commit)
	}
}

// TestModalInputFilter checks that a modal window holds back the
// owner's input and its popups', lets the ends of earlier presses
// through, and raises the modal window on a press.
func TestModalInputFilter(t *testing.T) {
	a, _ := newFakeApp()
	owner, _ := a.NewWindow(Options{})
	popup, _ := owner.NewPopup(PopupOptions{Width: 10, Height: 10})
	other, _ := a.NewWindow(Options{})

	// Pressed before the dialog opens: button 1, key 30, touch 7, pen.
	a.push(ButtonEvent{Window: owner, Button: ButtonLeft, Pressed: true})
	a.push(KeyEvent{Window: owner, Code: 30, Pressed: true})
	a.push(TouchEvent{Window: owner, ID: 7, Kind: TouchDown})
	a.push(PenEvent{Window: owner, Kind: PenDown})
	if n := len(pollAll(a)); n != 4 {
		t.Fatalf("before the dialog: %d events, want 4", n)
	}

	d, _ := a.NewWindow(Options{Owner: owner, Modal: true})
	fd := d.be.(*fakeWindow)
	held := []Event{
		KeyEvent{Window: owner, Code: 31, Pressed: true},
		KeyEvent{Window: owner, Code: 31}, // its press was held back
		TextEvent{Window: owner, Text: "x"},
		ScrollEvent{Window: popup, DY: 1},
		ScrollEvent{Window: owner, DY: 1},
		ButtonEvent{Window: popup, Button: ButtonRight, Pressed: true},
		ButtonEvent{Window: popup, Button: ButtonRight},
		TouchEvent{Window: owner, ID: 8, Kind: TouchDown},
		TouchEvent{Window: owner, ID: 8, Kind: TouchUp},
		DropEvent{Window: owner, Kind: DropEnter},
		GestureEvent{Window: owner, Kind: GesturePinchBegin},
		GestureEvent{Window: owner, Kind: GesturePinchEnd},
		IMEEvent{Window: owner},
	}
	passed := []Event{
		ButtonEvent{Window: owner, Button: ButtonLeft},
		KeyEvent{Window: owner, Code: 30},
		TouchEvent{Window: owner, ID: 7, Kind: TouchUp},
		PenEvent{Window: owner, Kind: PenUp},
		PointerEvent{Window: owner, Kind: PointerLeave},
		DropEvent{Window: owner, Kind: DropLeave},
		ResizeEvent{Window: owner, Width: 1, Height: 1},
		FocusEvent{Window: owner},
		CloseEvent{owner},
		KeyEvent{Window: other, Code: 40, Pressed: true},
		KeyEvent{Window: d, Code: 41, Pressed: true},
		postedEvent{},
	}
	for _, e := range held {
		a.push(e)
	}
	for _, e := range passed {
		a.push(e)
	}
	got := pollAll(a)
	if len(got) != len(passed) {
		t.Fatalf("got %d events %#v, want %#v", len(got), got, passed)
	}
	for i := range got {
		if !reflect.DeepEqual(got[i], passed[i]) {
			t.Errorf("event %d = %#v, want %#v", i, got[i], passed[i])
		}
	}
	// Two presses were held back (popup's right button, touch 8): each
	// raised the dialog.
	if len(fd.activated) != 2 {
		t.Errorf("dialog activated %d times, want 2", len(fd.activated))
	}

	// Hidden, the dialog holds nothing back; closed neither.
	d.Hide()
	a.push(KeyEvent{Window: owner, Code: 32, Pressed: true})
	if n := len(pollAll(a)); n != 1 {
		t.Errorf("with the dialog hidden: %d events, want 1", n)
	}
	d.Show()
	a.push(KeyEvent{Window: owner, Code: 33, Pressed: true})
	if n := len(pollAll(a)); n != 0 {
		t.Errorf("with the dialog shown again: %d events, want 0", n)
	}
	d.Close()
	a.push(KeyEvent{Window: owner, Code: 34, Pressed: true})
	if n := len(pollAll(a)); n != 1 {
		t.Errorf("after the dialog closed: %d events, want 1", n)
	}
}

// TestModalFilterAtDelivery checks that the filter applies when each
// event is handed out: input queued before a dialog opens, but handed
// out after, is held back.
func TestModalFilterAtDelivery(t *testing.T) {
	a, _ := newFakeApp()
	owner, _ := a.NewWindow(Options{})
	a.push(KeyEvent{Window: owner, Code: 1, Pressed: true})
	a.push(KeyEvent{Window: owner, Code: 2, Pressed: true})
	var got []Event
	for e := range a.PollTimeout(0) {
		got = append(got, e)
		if len(got) == 1 {
			if _, err := a.NewWindow(Options{Owner: owner, Modal: true}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(got) != 1 {
		t.Errorf("got %d events, want 1 (the second held back)", len(got))
	}
}

func TestModalNestedAndModeless(t *testing.T) {
	a, _ := newFakeApp()
	owner, _ := a.NewWindow(Options{})
	modeless, _ := a.NewWindow(Options{Owner: owner})
	a.push(KeyEvent{Window: owner, Code: 1, Pressed: true})
	if n := len(pollAll(a)); n != 1 {
		t.Errorf("a modeless owned window held back input (%d events)", n)
	}
	d1, _ := a.NewWindow(Options{Owner: owner, Modal: true})
	d2, _ := a.NewWindow(Options{Owner: d1, Modal: true})
	a.push(ButtonEvent{Window: owner, Button: ButtonLeft, Pressed: true})
	a.push(ButtonEvent{Window: d1, Button: ButtonLeft, Pressed: true})
	a.push(ButtonEvent{Window: d2, Button: ButtonLeft, Pressed: true})
	a.push(ButtonEvent{Window: modeless, Button: ButtonLeft, Pressed: true})
	got := pollAll(a)
	if len(got) != 2 || got[0].Target() != d2 || got[1].Target() != modeless {
		t.Errorf("nested: got %#v, want d2's and the modeless window's presses", got)
	}
	// Both held-back presses raised the innermost dialog.
	if n := len(d2.be.(*fakeWindow).activated); n != 2 {
		t.Errorf("innermost dialog activated %d times, want 2", n)
	}
	if n := len(d1.be.(*fakeWindow).activated); n != 0 {
		t.Errorf("outer dialog activated %d times, want 0", n)
	}
}

// TestModalHeldPressEndsOnPopup checks that a press on a window whose
// release goes to its popup (an X11 menu grab) is not remembered: the
// window's motion is held back once a modal window opens.
func TestModalHeldPressEndsOnPopup(t *testing.T) {
	a, _ := newFakeApp()
	owner, _ := a.NewWindow(Options{})
	popup, _ := owner.NewPopup(PopupOptions{Width: 10, Height: 10})
	a.push(ButtonEvent{Window: owner, Button: ButtonLeft, Pressed: true})
	a.push(ButtonEvent{Window: popup, Button: ButtonLeft})
	pollAll(a)
	if owner.held.buttons != 0 {
		t.Errorf("held buttons %b after the release on the popup", owner.held.buttons)
	}
	popup.Close()
	if _, err := a.NewWindow(Options{Owner: owner, Modal: true}); err != nil {
		t.Fatal(err)
	}
	a.push(PointerEvent{Window: owner, Kind: PointerMove})
	if got := pollAll(a); len(got) != 0 {
		t.Errorf("got %#v, want the motion held back", got)
	}
}

// TestModalHeldPopupCases checks that a popup losing the focus keeps
// the keys held on its window, and that a press on a popup that closes
// before its release is forgotten.
func TestModalHeldPopupCases(t *testing.T) {
	a, _ := newFakeApp()
	owner, _ := a.NewWindow(Options{})
	popup, _ := owner.NewPopup(PopupOptions{Width: 10, Height: 10})
	a.push(KeyEvent{Window: owner, Code: 50, Pressed: true})
	a.push(ButtonEvent{Window: popup, Button: ButtonLeft, Pressed: true})
	a.push(FocusEvent{Window: popup})
	pollAll(a)
	popup.Close()
	if len(owner.held.keys) != 1 || owner.held.buttons != 0 {
		t.Errorf("held after the popup went: keys %v, buttons %b", owner.held.keys, owner.held.buttons)
	}
	if _, err := a.NewWindow(Options{Owner: owner, Modal: true}); err != nil {
		t.Fatal(err)
	}
	a.push(PointerEvent{Window: owner, Kind: PointerMove})
	a.push(KeyEvent{Window: owner, Code: 50})
	if got := pollAll(a); len(got) != 1 {
		t.Errorf("got %#v, want only the key's release", got)
	}
}

// TestModalMenuAndDrop checks that a modal window holds back the
// owner's menu events, and lets a drag that came over the owner before
// it opened end with its drop, holding back its moves.
func TestModalMenuAndDrop(t *testing.T) {
	a, _ := newFakeApp()
	owner, _ := a.NewWindow(Options{})
	popup, _ := owner.NewPopup(PopupOptions{Width: 10, Height: 10})
	a.push(DropEvent{Window: popup, Kind: DropEnter})
	a.push(DropEvent{Window: owner, Kind: DropEnter, X: 5, Y: 6})
	pollAll(a)
	popup.Close() // during its drag: no leave comes
	if _, err := a.NewWindow(Options{Owner: owner, Modal: true}); err != nil {
		t.Fatal(err)
	}
	a.push(DropEvent{Window: owner, Kind: DropMove, X: 50, Y: 60})
	a.push(DropEvent{Window: owner, Kind: DropDrop, X: 70, Y: 80})
	pass := []Event{DropEvent{Window: owner, Kind: DropDrop, X: 5, Y: 6}}
	a.push(MenuEvent{Window: owner, ID: 1})
	a.push(DropEvent{Window: owner, Kind: DropEnter})
	a.push(DropEvent{Window: owner, Kind: DropMove})
	a.push(DropEvent{Window: owner, Kind: DropDrop})
	if got := pollAll(a); !reflect.DeepEqual(got, pass) {
		t.Errorf("got %#v, want %#v", got, pass)
	}
	// A drag that entered while the modal window was open ends held
	// back, and does not let a later one through.
	a.push(DropEvent{Window: owner, Kind: DropEnter})
	a.push(DropEvent{Window: owner, Kind: DropDrop})
	if got := pollAll(a); len(got) != 0 {
		t.Errorf("got %#v, want nothing", got)
	}
}

// A native sheet (macOS) holds back its window's input as a modal window
// does, without one of the app's own to raise.
func TestSheetInputFilter(t *testing.T) {
	a, _ := newFakeApp()
	w, _ := a.NewWindow(Options{})
	popup, _ := w.NewPopup(PopupOptions{Width: 10, Height: 10})
	other, _ := a.NewWindow(Options{})
	a.push(ButtonEvent{Window: w, Button: ButtonLeft, Pressed: true})
	a.push(KeyEvent{Window: w, Code: 30, Pressed: true})
	a.push(DropEvent{Window: w, Kind: DropEnter, X: 5, Y: 6})
	pollAll(a)

	w.sheet = true
	for _, e := range []Event{
		ButtonEvent{Window: w, Button: ButtonRight, Pressed: true},
		ButtonEvent{Window: w, Button: ButtonRight},
		ButtonEvent{Window: popup, Button: ButtonRight, Pressed: true},
		TouchEvent{Window: w, ID: 1, Kind: TouchDown},
		PenEvent{Window: w, Kind: PenDown},
		KeyEvent{Window: w, Code: 36, Pressed: true},
		KeyEvent{Window: w, Code: 36}, // Return, which closed the sheet
		TextEvent{Window: w, Text: "x"},
		ScrollEvent{Window: w, DY: 1},
		MenuEvent{Window: w, ID: 1},
		DropEvent{Window: w, Kind: DropMove, X: 50, Y: 60},
	} {
		a.push(e)
	}
	pass := []Event{
		ButtonEvent{Window: w, Button: ButtonLeft},
		KeyEvent{Window: w, Code: 30},
		DropEvent{Window: w, Kind: DropDrop, X: 5, Y: 6},
		ScrollEvent{Window: other, DY: 1},
		FocusEvent{w, false},
		CloseEvent{w},
	}
	for _, e := range pass {
		if d, ok := e.(DropEvent); ok {
			d.X, d.Y = 70, 80
			e = d
		}
		a.push(e)
	}
	if got := pollAll(a); !reflect.DeepEqual(got, pass) {
		t.Errorf("got %#v, want %#v", got, pass)
	}

	w.sheet = false
	a.push(KeyEvent{Window: w, Code: 36, Pressed: true})
	if got := pollAll(a); len(got) != 1 {
		t.Errorf("after the sheet: got %#v, want the key press", got)
	}
}

// inModal: a dialog, its owner, a tool window of either, but not a
// window beside them, nor any once the dialog has closed.
func TestInModal(t *testing.T) {
	a, _ := newFakeApp()
	open := func(o Options) *Window {
		t.Helper()
		w, err := a.NewWindow(o)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	owner, beside := open(Options{}), open(Options{})
	tool := open(Options{Owner: owner, ToolWindow: true})
	if owner.inModal() || tool.inModal() {
		t.Error("in a modal window with none open")
	}
	dialog := open(Options{Owner: owner, Modal: true})
	dialogTool := open(Options{Owner: dialog, ToolWindow: true})
	for name, w := range map[string]*Window{"owner": owner, "tool": tool, "dialog": dialog, "dialog's tool": dialogTool} {
		if !w.inModal() {
			t.Errorf("%s: not in a modal window", name)
		}
	}
	if beside.inModal() {
		t.Error("a window beside is in a modal window")
	}
	dialog.Close()
	if owner.inModal() || tool.inModal() {
		t.Error("still in a modal window after it closed")
	}
}

// The End of a finger scroll that the app was shown gets through to a
// window that is held back, without one it was not shown does not (#282).
func TestSheetScrollEnd(t *testing.T) {
	a, _ := newFakeApp()
	w, _ := a.NewWindow(Options{})
	end := ScrollEvent{Window: w, Precise: true, End: true}
	a.push(ScrollEvent{Window: w, DY: 1, Precise: true})
	pollAll(a)
	w.sheet = true
	a.push(ScrollEvent{Window: w, DY: 1, Precise: true})
	a.push(end)
	a.push(ScrollEvent{Window: w, DY: 1, Precise: true})
	a.push(end) // no second one
	if got := pollAll(a); !reflect.DeepEqual(got, []Event{end}) {
		t.Errorf("got %#v", got)
	}
}
