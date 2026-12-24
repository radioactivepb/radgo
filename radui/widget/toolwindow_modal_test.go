package widget

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/window"
)

// A dialog window's Root opens tool windows too, and closing the dialog
// closes them.
func TestDialogWindowOpensToolWindow(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
	df, _ := dialogFactory(nil)
	tf, tools := toolFactory(nil)
	r.newDialogHost, r.newToolHost = df, tf
	d := NewDialog("Settings", NewLabel("x"))
	d.AddCancelButton("", nil)
	if err := r.ShowDialogWindow(d); err != nil {
		t.Fatal(err)
	}
	c := d.child
	if c == nil {
		t.Fatal("no dialog Root")
	}
	if _, err := c.OpenToolWindow(NewLabel("palette"), nil); err != nil {
		t.Fatalf("OpenToolWindow on a dialog window's Root: %v", err)
	}
	d.Close()
	if len(*tools) != 1 || !(*tools)[0].closed {
		t.Error("the dialog's tool window stayed open after the dialog closed")
	}
}

// While the owner shows a modal dialog, a tool window takes no input:
// no key presses, button presses or close button.
func TestToolWindowBlockedByOwnerModal(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
	f, _ := toolFactory(nil)
	r.newToolHost = f
	clicks := 0
	b := NewButton("Do", func() { clicks++ })
	asked := 0
	c, err := r.OpenToolWindow(b, &ToolWindowOptions{OnClose: func() { asked++ }})
	if err != nil {
		t.Fatal(err)
	}
	c.Layout()
	p := winCenterOf(b)
	click := func() {
		c.Step(window.PointerEvent{X: p.X, Y: p.Y})
		c.Step(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: p.X, Y: p.Y})
		c.Step(window.ButtonEvent{Button: window.ButtonLeft, X: p.X, Y: p.Y})
	}
	click()
	if clicks != 1 {
		t.Fatalf("click without a modal: %d", clicks)
	}
	// A press held when the modal opens is cancelled: its release does
	// not click.
	c.SetFocus(b)
	c.Step(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: p.X, Y: p.Y})
	dlg := NewDialog("Sure?", NewLabel("x"))
	r.ShowDialog(dlg)
	c.Step(window.ButtonEvent{Button: window.ButtonLeft, X: p.X, Y: p.Y})
	click()
	c.Step(window.KeyEvent{Key: window.KeySpace, Pressed: true})
	c.Step(window.KeyEvent{Key: window.KeySpace})
	c.Step(window.CloseEvent{})
	if clicks != 1 || asked != 0 {
		t.Errorf("behind a modal: clicks %d, close asked %d; want 1, 0", clicks, asked)
	}
	if c.Focus() != nil {
		t.Error("the tool window kept the focus behind the modal")
	}
	dlg.Close()
	if err := r.Step(nil); err != nil { // steps the tool window too
		t.Fatal(err)
	}
	if c.Focus() != b {
		t.Errorf("focus after the modal: %v, want the button", c.Focus())
	}
	click()
	if clicks != 2 {
		t.Errorf("after the modal closed: clicks %d, want 2", clicks)
	}
}

// A tool window of a dialog window waits while another dialog window
// is over that dialog.
func TestToolWindowOfCoveredDialogBlocked(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("main"))
	df, _ := dialogFactory(nil)
	tf, _ := toolFactory(nil)
	r.newDialogHost, r.newToolHost = df, tf
	d1 := NewDialog("Settings", NewLabel("x"))
	if err := r.ShowDialogWindow(d1); err != nil {
		t.Fatal(err)
	}
	c, err := d1.child.OpenToolWindow(NewLabel("palette"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.toolBlocked() {
		t.Fatal("blocked with no dialog over Settings")
	}
	d2 := NewDialog("Sure?", NewLabel("y"))
	if err := r.ShowDialogWindow(d2); err != nil {
		t.Fatal(err)
	}
	if len(r.dialogRoots) != 2 {
		t.Fatalf("%d dialog Roots on the main Root, want 2", len(r.dialogRoots))
	}
	if !c.toolBlocked() {
		t.Error("the palette takes input under a second dialog")
	}
}

func winCenterOf(w Widget) struct{ X, Y float64 } {
	r := w.WidgetBase().WindowRect()
	return struct{ X, Y float64 }{r.X + r.W/2, r.Y + r.H/2}
}

// Without an end point (Wayland), a drop over one of the process's
// windows that nothing took is not dropped outside; one after the drag
// left them a while before is.
func TestDragDroppedOutsideNoPoint(t *testing.T) {
	for _, tc := range []struct {
		name    string
		over    bool          // a DropEnter of the session at the end
		leftAgo time.Duration // a DropLeave that long before the end
		outside bool
	}{
		{"over own window", true, 0, false},
		{"left at the end", false, 10 * time.Millisecond, false},
		{"left long before", false, time.Second, true},
	} {
		host := &dragHost{testHost: newTestHost(300, 200)}
		src := NewLabel("source")
		r := NewRoot(host, testTheme(t, Light))
		now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
		r.clock = func() time.Time { return now }
		r.SetContent(Column(src).WithPadding(Pad(10)))
		r.Layout()
		d := &Drag{Source: src, Label: "x"}
		click0 := src.WindowRect()
		move(r, click0.X+2, click0.Y+2)
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: click0.X + 2, Y: click0.Y + 2})
		if !r.BeginDrag(d) {
			t.Fatalf("%s: BeginDrag failed", tc.name)
		}
		move(r, 600, 50)
		if !d.out {
			t.Fatalf("%s: not handed out", tc.name)
		}
		r.Handle(window.DropEvent{Kind: window.DropEnter, X: 5, Y: 5, Mimes: []string{ownDragMime}})
		if !tc.over {
			r.Handle(window.DropEvent{Kind: window.DropLeave})
			now = now.Add(tc.leftAgo)
		}
		r.Handle(window.DragEndEvent{Action: window.DragNone, Kind: window.DragEndDropped})
		if d.DroppedOutside() != tc.outside {
			t.Errorf("%s: DroppedOutside %v, want %v", tc.name, d.DroppedOutside(), tc.outside)
		}
	}
}
