package widget

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// hoverRow shows its button only while the pointer is on it, by hiding
// it or by taking it out.
type hoverRow struct {
	Flex
	btn    *MenuButton
	remove bool
}

func (h *hoverRow) Event(e Event) bool {
	if p, ok := e.(*PointerEvent); ok && (p.Kind == PointerEnter || p.Kind == PointerLeave) {
		on := p.Kind == PointerEnter
		switch {
		case !h.remove:
			h.btn.SetHidden(!on)
		case on:
			h.SetChildren(h.btn)
		default:
			h.SetChildren()
		}
	}
	return false
}

// The menu of a button that shows on hover stays while the pointer goes
// to it, and closes with the page around it.
func TestHoverButtonKeepsMenu(t *testing.T) {
	for _, remove := range []bool{false, true} {
		ran := false
		row := &hoverRow{btn: NewMenuButton("More", &MenuItem{Label: "Delete", Action: func() { ran = true }}), remove: remove}
		row.SetChildren(row.btn)
		page := Column(row)
		r, _ := newTestRoot(t, 400, 300, Column(page))
		r.Layout()
		b := row.btn.WindowRect()
		click(r, b.X+5, b.Y+5)
		r.Layout()
		if len(r.layers) != 1 {
			t.Fatalf("%d layers, want the menu", len(r.layers))
		}
		m := r.layers[0].Widget.(*menu).WindowRect()
		at := gfx.Point{X: m.X + 20, Y: m.Y + m.H/2}
		r.Handle(window.PointerEvent{Kind: window.PointerMove, X: at.X, Y: at.Y})
		r.Layout()
		if remove && row.btn.Root() != nil || !remove && !row.btn.Hidden() {
			t.Fatal("the button still shows")
		}
		if len(r.layers) != 1 {
			t.Errorf("remove=%v: the menu closed as the pointer moved to it", remove)
			continue
		}
		if !remove {
			page.SetHidden(true)
			r.Layout()
			if len(r.layers) != 0 {
				t.Error("the menu is still open on a hidden page")
			}
			continue
		}
		click(r, at.X, at.Y)
		if !ran {
			t.Error("the item did not run")
		}
	}
}

// A menu of something in a row stays while the list rebuilds its rows or
// scrolls them away, and closes with the row or the list.
func TestRowMenuSurvivesRefresh(t *testing.T) {
	type rows interface {
		Widget
		Refresh()
		SetCount(int)
	}
	labels := map[string]Widget{}
	row := func(i int, _ Widget) Widget {
		l := NewLabel(fmt.Sprint("row ", i))
		l.ContextMenu = func() []*MenuItem { return []*MenuItem{{Label: "Copy"}} }
		labels[l.Text()] = l
		return l
	}
	for name, mk := range map[string]func() rows{
		"list": func() rows {
			l := NewList(50, nil)
			l.Row = row
			return l
		},
		"variable": func() rows {
			l := NewList(50, nil)
			l.Row = row
			l.SetVariableHeight(true)
			return l
		},
		"grid": func() rows {
			g := NewGridView(50, nil)
			g.Tile = row
			return g
		},
	} {
		for _, what := range []string{"refresh", "scroll", "gone", "removed"} {
			l := mk()
			l.WidgetBase().Grow = 1
			col := Column(l)
			r, _ := newTestRoot(t, 300, 300, col)
			r.Layout()
			w := labels["row 1"].WidgetBase().WindowRect()
			r.Handle(window.PointerEvent{Kind: window.PointerMove, X: w.X + 3, Y: w.Y + 3})
			r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: true, X: w.X + 3, Y: w.Y + 3})
			r.Handle(window.ButtonEvent{Button: window.ButtonRight, X: w.X + 3, Y: w.Y + 3})
			r.Layout()
			if len(r.layers) != 1 {
				t.Fatalf("%s: %d layers, want the menu", name, len(r.layers))
			}
			want := 1
			switch what {
			case "refresh":
				l.Refresh()
			case "scroll":
				switch l := l.(type) {
				case *List:
					l.ScrollToRow(49)
				case *GridView:
					l.ScrollToTile(49)
				}
				r.Layout()
				if o := r.layers; len(o) == 1 && o[0].Owner.WidgetBase().root != nil {
					t.Fatalf("%s: the row did not scroll away", name)
				}
			case "gone":
				l.SetCount(1)
				want = 0
			case "removed":
				l.Refresh()
				r.Layout()
				col.SetChildren()
				want = 0
			}
			r.Layout()
			r.Layout()
			if len(r.layers) != want {
				t.Errorf("%s, %s: %d menus open, want %d", name, what, len(r.layers), want)
			}
		}
	}
}

// A dialog that reports on work a popover's button started shows over the
// popover, which keeps what was typed in it.
func TestDialogAfterWorkKeepsPopover(t *testing.T) {
	popover := func(do func(r *Root)) *Root {
		r, _ := newTestRoot(t, 500, 400, nil)
		save := NewButton("Save", func() { do(r) })
		open := NewButton("Rename", nil)
		r.SetContent(Column(open))
		r.Layout()
		open.ShowPopover(Column(save), window.PopupBelow, nil)
		r.Layout()
		b := save.WindowRect()
		click(r, b.X+5, b.Y+5)
		return r
	}
	var task *Task
	fail := errors.New("no")
	r := popover(func(r *Root) {
		task = r.Go(context.Background(), func(context.Context, func(TaskProgress)) error { return fail },
			&TaskOptions{OnDone: func(err error) { r.Alert("Could not save", err.Error(), nil) }})
	})
	<-task.Done()
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	if len(r.layers) != 2 {
		t.Errorf("task: %d layers, want the popover and the dialog", len(r.layers))
	}
	// Later, a dialog from elsewhere still closes one.
	r = popover(func(*Root) {})
	r.Alert("Session expired", "", nil)
	if len(r.layers) != 1 {
		t.Errorf("elsewhere: %d layers, want the dialog", len(r.layers))
	}
}

// A field taken out of the tree while its message is held gets its room
// when it shows again, here in another Root.
func TestHeldMessageLeavesWithField(t *testing.T) {
	f := NewTextField("")
	f.Validate = func(string) error { return errors.New("bad") }
	other := NewButton("x", nil)
	col := Column(f, other)
	r, _ := newTestRoot(t, 400, 300, col)
	r.SetFocus(f)
	typeText(r, "a")
	r.Layout()
	b := other.WindowRect()
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: b.X + 5, Y: b.Y + 5})
	h := f.rect.H
	col.SetChildren(other)
	r2, _ := newTestRoot(t, 400, 300, Column(f))
	r2.Layout()
	if f.rect.H <= h {
		t.Errorf("field is %v high with a message, %v without", f.rect.H, h)
	}
	if len(r.heldMsgs) != 0 {
		t.Errorf("%d messages still held", len(r.heldMsgs))
	}
}

// A press that ends without a release (a finger that starts to pan, say) asks for
// the frame that shows the held message.
func TestHeldMessageAsksForFrame(t *testing.T) {
	f := NewTextField("")
	f.Validate = func(string) error { return errors.New("bad") }
	other := NewButton("x", nil)
	r, _ := newTestRoot(t, 400, 300, Column(f, other))
	r.SetFocus(f)
	typeText(r, "a")
	r.Layout()
	b := other.WindowRect()
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: b.X + 5, Y: b.Y + 5})
	r.anims = nil
	r.Layout()
	r.dirty, r.needLayout = false, false
	r.buttons = 0
	if d := r.Deadline(); d != 0 {
		t.Errorf("Deadline %v, want 0", d)
	}
}

// The system's scrolling on after a flick does not run the value on.
func TestMomentumDoesNotStep(t *testing.T) {
	s := NewSpinBox(0, 1000, 100, 1, nil)
	c := NewCalendar(time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC), nil)
	r, _ := newTestRoot(t, 400, 500, Column(s, c))
	r.SetFocus(s.field)
	r.Layout()
	for _, w := range []Widget{s, c} {
		b := w.WidgetBase().WindowRect()
		for range 30 {
			r.Handle(window.ScrollEvent{DY: 4, Precise: true, Momentum: true, X: b.X + 20, Y: b.Y + 10})
		}
	}
	if s.Value() != 100 || c.year != 2026 || c.month != time.March {
		t.Errorf("after a flick: value %v, month %v %d", s.Value(), c.month, c.year)
	}
}

// A dialog that comes from a dialog window that a popover's button opened
// leaves the popover too.
func TestDialogFromDialogWindowKeepsPopover(t *testing.T) {
	r, _ := newTestRoot(t, 500, 400, nil)
	f, _ := dialogFactory(nil)
	r.newDialogHost = f
	var d *Dialog
	del := NewButton("Delete", func() {
		d = NewDialog("Delete?", NewLabel("Really?"))
		d.AddButton("Yes", ButtonPrimary, func() bool {
			r.Alert("Could not delete", "", nil)
			return true
		})
		if err := r.ShowDialogWindow(d); err != nil {
			t.Error(err)
		}
	})
	open := NewButton("More", nil)
	r.SetContent(Column(open))
	open.ShowPopover(Column(del), window.PopupBelow, nil)
	r.Layout()
	press(r, window.KeyEnter, 0)
	if d == nil {
		t.Fatal("no dialog")
	}
	press(d.Root(), window.KeyEnter, 0)
	if len(r.layers) != 2 {
		t.Errorf("%d layers, want the popover and the alert", len(r.layers))
	}
}
