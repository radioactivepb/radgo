package widget

import (
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/window"
	"testing"
	"time"
)

// TestCalendarMidnightDST: in a time zone whose clocks go forward
// at midnight (Asia/Beirut: last Sunday of March, 00:00 -> 01:00), a
// month whose top left cell is that day must still mark the chosen day
// and today, and know which cell the keyboard cursor is in.
func TestCalendarMidnightDST(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Beirut")
	if err != nil {
		t.Skip(err)
	}
	sel := time.Date(2026, 4, 15, 0, 0, 0, 0, loc)
	c := NewCalendar(sel, nil)
	c.Locale = "en-US" // weeks start on Sunday: the grid of April 2026 starts on 29 March
	c.Today = time.Date(2026, 4, 20, 9, 0, 0, 0, loc)
	r, _ := newTestRoot(t, 400, 400, c)
	r.Layout()
	first := c.firstCell()
	t.Logf("first cell: %v", first)
	selected, today := 0, 0
	for i := 0; i < 42; i++ {
		day := first.AddDate(0, 0, i)
		s := c.state(i, day)
		if s.Selected {
			selected++
		}
		if s.Today {
			today++
		}
	}
	if selected != 1 {
		t.Errorf("April 2026 in Asia/Beirut: %d cells are marked as the chosen day (15 April), want 1", selected)
	}
	if today != 1 {
		t.Errorf("April 2026 in Asia/Beirut: %d cells are marked as today (20 April), want 1", today)
	}
	if i := c.cellOf(c.cursor); i < 0 {
		t.Errorf("cellOf(cursor %v) = %d: the keyboard cursor's day is not found in the grid", c.cursor, i)
	}
	// The same month in a zone without the midnight change is fine.
	c2 := NewCalendar(time.Date(2026, 4, 15, 0, 0, 0, 0, time.UTC), nil)
	c2.Locale = "en-US"
	r2, _ := newTestRoot(t, 400, 400, c2)
	r2.Layout()
	if i := c2.cellOf(c2.cursor); i < 0 {
		t.Errorf("UTC: cellOf(cursor) = %d", i)
	}
}

// TestSliderReversedStepKeys: "Max may be below Min". On such a
// slider Right must move the knob to the right whether Step is set or
// not; with Step set it moves left (and is stuck at the left end).
func TestSliderReversedStepKeys(t *testing.T) {
	for _, step := range []float64{0, 5} {
		s := NewSlider(100, 0, 50, nil) // Min (100) at the left, Max (0) at the right
		s.Step = step
		r, _ := newTestRoot(t, 300, 60, s)
		r.Layout()
		s.Focus()
		x0 := s.knobX()
		press(r, window.KeyRight, 0)
		if x1 := s.knobX(); !(x1 > x0) {
			t.Errorf("Step %v: Right moved the knob from x=%.1f to x=%.1f (value %v), want to the right", step, x0, x1, s.Value())
		}
		s.SetValue(100) // the left end
		x0 = s.knobX()
		press(r, window.KeyRight, 0)
		if x1 := s.knobX(); !(x1 > x0) {
			t.Errorf("Step %v: at the left end Right left the knob at x=%.1f (value %v)", step, x1, s.Value())
		}
	}
}

// TestSpinBoxNaN: "Text that is not a number goes back to the
// value", but typing or pasting "nan" sets the value to Min and calls
// OnChange.
func TestSpinBoxNaN(t *testing.T) {
	calls := 0
	s := NewSpinBox(-10, 10, 5, 1, func(float64) { calls++ })
	r, _ := newTestRoot(t, 300, 60, s)
	r.Layout()
	s.Field().Focus()
	s.Field().SetText("nan")
	press(r, window.KeyEnter, 0)
	if s.Value() != 5 || calls != 0 {
		t.Errorf("after typing \"nan\" and Enter: value %v (want 5), OnChange called %d times (want 0), field %q", s.Value(), calls, s.Field().Text())
	}
}

// TestTableColumnsShrinkDuringResize: Table.Columns is an exported
// field an app may replace (a column chooser). Replacing it with fewer
// columns while the user holds a header edge, or just before the next
// header press, must not panic.
func TestTableColumnsShrinkDuringResize(t *testing.T) {
	cols := func(n int) []TableColumn {
		out := make([]TableColumn, n)
		for i := range out {
			out[i] = TableColumn{Title: "c", Width: 60}
		}
		return out
	}
	t.Run("drag", func(t *testing.T) {
		tb := NewTable(cols(3), 5, func(r, c int) string { return "x" })
		r, _ := newTestRoot(t, 400, 200, tb)
		r.Layout()
		x := tb.endX(2) // the end edge of the last column
		move(r, x, 5)
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: 5})
		tb.Columns = cols(1) // the app hides two columns (a timer, a shortcut)
		tb.Relayout()
		r.Layout()
		defer func() {
			if v := recover(); v != nil {
				t.Errorf("pointer move after Columns shrank during a column resize: panic: %v", v)
			}
		}()
		move(r, x+10, 5)
	})
	t.Run("press", func(t *testing.T) {
		tb := NewTable(cols(3), 5, func(r, c int) string { return "x" })
		r, _ := newTestRoot(t, 400, 200, tb)
		r.Layout()
		x := tb.endX(2)
		move(r, x, 5)
		tb.Columns = cols(1) // changed in a callback; no frame has laid it out yet
		tb.Relayout()
		defer func() {
			if v := recover(); v != nil {
				t.Errorf("header press after Columns shrank, before the next layout: panic: %v", v)
			}
		}()
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: 5})
	})
}

// TestListSetCountDuringDrag: OnMove promises rows in [0, Count)
// and a gap from 0 to Count. When the model shrinks (SetCount) while the
// user holds a reorder drag, the release must not report rows that no
// longer exist (TabBar drops its drag in Insert and Remove for the same
// reason).
func TestListSetCountDuringDrag(t *testing.T) {
	l := NewList(10, func(i int) string { return "row" })
	l.Reorderable = true
	var gotRows []int
	gotTo, called := -1, false
	l.OnMove = func(rows []int, to int) { gotRows, gotTo, called = append([]int(nil), rows...), to, true }
	r, _ := newTestRoot(t, 200, 400, l)
	r.Layout()
	h := l.rowH()
	y := 8*h + h/2 // row 8
	move(r, 50, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 50, Y: y})
	move(r, 50, y-20) // the drag starts
	l.SetCount(3)     // the data changed under the drag (a refresh from the network)
	r.Layout()
	move(r, 50, h+2) // near the gap after row 0
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: 50, Y: h + 2})
	if called {
		for _, row := range gotRows {
			if row < 0 || row >= l.Count() {
				t.Errorf("OnMove(%v, %d) with Count() = %d: row %d does not exist", gotRows, gotTo, l.Count(), row)
			}
		}
		if gotTo < 0 || gotTo > l.Count() {
			t.Errorf("OnMove(%v, %d) with Count() = %d: gap out of range", gotRows, gotTo, l.Count())
		}
	}
	for _, i := range l.Selected() {
		if i >= l.Count() {
			t.Errorf("after the drop row %d is selected, Count() = %d", i, l.Count())
		}
	}
}

// TestSpinBoxCancelKeepsRepeating: a press held on a step arrow
// repeats on a timer. When the capture ends without a release (the app
// disables or hides the spin box from OnChange; PointerCancel), the
// repeat must stop. It goes on, on a disabled widget, to Max.
func TestSpinBoxCancelKeepsRepeating(t *testing.T) {
	for _, how := range []string{"disable", "hide"} {
		var s *SpinBox
		calls := 0
		s = NewSpinBox(0, 100, 0, 1, func(v float64) {
			calls++
			if v >= 3 { // "that is enough": the app locks the control
				if how == "disable" {
					s.SetDisabled(true)
				} else {
					s.SetHidden(true)
				}
			}
		})
		r, _ := newTestRoot(t, 300, 60, Column(s, NewButton("other", nil)))
		now := time.Unix(1000, 0)
		r.clock = func() time.Time { return now }
		r.Layout()
		up, _ := s.arrows()
		o := s.WindowRect()
		x, y := o.X+up.X+up.W/2, o.Y+up.Y+up.H/2
		move(r, x, y)
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
		for i := 0; i < 200; i++ { // 20 s with the button held
			now = now.Add(100 * time.Millisecond)
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
		}
		if s.Value() != 3 {
			t.Errorf("%s at 3 while the arrow is held: value went on to %v (OnChange called %d times)", how, s.Value(), calls)
		}
		if d := r.Deadline(); d >= 0 && d <= 100*time.Millisecond {
			t.Errorf("%s: the repeat timer is still running (Deadline %v)", how, d)
		}
		if s.press != 0 {
			t.Errorf("%s: press = %d after the capture was cancelled", how, s.press)
		}
	}
}

// TestRemovedWidgetGetsNoPointerCancel: PointerCancel is "a
// capture ended without a release (the widget was removed)", but a
// captured widget that leaves the tree gets no event at all, so it keeps
// its drag state. A List put back later shows the drop line of the old
// drag, and the next plain click on a row moves that row.
func TestRemovedWidgetGetsNoPointerCancel(t *testing.T) {
	l := NewList(10, func(i int) string { return "row" })
	l.Reorderable = true
	moves := 0
	l.OnMove = func(rows []int, to int) { moves++ }
	r, _ := newTestRoot(t, 200, 400, l)
	r.Layout()
	h := l.rowH()
	y := 8*h + h/2
	move(r, 50, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 50, Y: y})
	move(r, 50, 2*h) // dragging row 8 to the gap before row 2
	if !l.dragging {
		t.Fatal("no drag")
	}
	other := NewLabel("loading")
	r.SetContent(other) // the app swaps the view (navigation, a refresh)
	r.Layout()
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: 50, Y: 2 * h})
	if l.dragging {
		t.Errorf("the list was removed during a drag and is still dragging: it got no PointerCancel")
	}
	r.SetContent(l) // and back
	r.Layout()
	click(r, 50, 5*h+h/2) // a plain click on row 5
	if moves != 0 {
		t.Errorf("a plain click after the list came back called OnMove %d times", moves)
	}

	// The same for a SpinBox arrow: press stays set, Intercepts then
	// takes every press from the field.
	s := NewSpinBox(0, 100, 0, 1, nil)
	r.SetContent(s)
	r.Layout()
	up, _ := s.arrows()
	move(r, up.X+up.W/2, up.Y+up.H/2)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: up.X + up.W/2, Y: up.Y + up.H/2})
	r.SetContent(other)
	r.Layout()
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: up.X + up.W/2, Y: up.Y + up.H/2})
	r.SetContent(s)
	r.Layout()
	if got := r.hitTest(gfx.Point{X: 20, Y: s.Size().H / 2}); got != Widget(s.Field()) {
		t.Errorf("after the spin box came back a press on its text goes to %T, want the field (press = %d)", got, s.press)
	}
}

// TestRichTextCancelKeepsDragging: selectable text whose drag is
// cancelled (its tab page is hidden with the button down) keeps
// selecting when it is shown again: moving the pointer over it, with no
// button held, changes the selection.
func TestRichTextCancelKeepsDragging(t *testing.T) {
	rt := NewRichText(Span{Text: "The quick brown fox jumps over the lazy dog"})
	rt.Selectable = true
	r, _ := newTestRoot(t, 500, 100, rt)
	r.Layout()
	move(r, 10, 8)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 10, Y: 8})
	move(r, 60, 8)
	rt.SetHidden(true) // Ctrl+Tab to another page, a view switch from a shortcut
	r.Layout()
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: 60, Y: 8})
	rt.SetHidden(false)
	r.Layout()
	a0, b0 := rt.Selection()
	move(r, 300, 8) // no button is down
	if a, b := rt.Selection(); a != a0 || b != b0 {
		t.Errorf("moving the pointer with no button down changed the selection from [%d,%d) to [%d,%d)", a0, b0, a, b)
	}
}

// TestShowDialogTwice: showing a dialog that is already showing (a
// cached dialog behind a shortcut pressed twice, an error dialog shown
// again by a retry) pushes a second modal layer with the same widget and
// forgets the first. Close then removes one; the other stays for good,
// with nothing to click and no way to dismiss it, and the window takes
// no more input.
func TestShowDialogTwice(t *testing.T) {
	clicks := 0
	btn := NewButton("under", func() { clicks++ })
	r, _ := newTestRoot(t, 400, 300, btn)
	d := NewDialog("Connection lost", NewLabel("Retrying"))
	d.AddButton("OK", ButtonPrimary, nil)
	r.ShowDialog(d)
	r.ShowDialog(d)
	r.Layout()
	d.Close()
	d.Close()
	press(r, window.KeyEscape, 0)
	r.Layout()
	if n := len(r.Layers()); n != 0 {
		t.Errorf("after Close, Close and Escape %d layer is still shown (modal: %v)", n, r.modalOpen())
	}
	click(r, 5, 5)
	if clicks != 1 {
		t.Errorf("a click on the button under the closed dialog did not reach it (clicks = %d)", clicks)
	}
}
