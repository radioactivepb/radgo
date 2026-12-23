package widget

// A press moves the focus without scrolling: the content must stay
// under the pointer until the release (#168).

import (
	"fmt"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// cutView puts w between two fillers in a ScrollView and scrolls so the
// view's edge cuts w, leaving show pixels of it: at the bottom edge, or
// at the top edge.
func cutView(t *testing.T, w Widget, show float64, top bool) (*Root, *ScrollView) {
	t.Helper()
	sv := NewScrollView(Column(&tallBox{want: 400}, w, &tallBox{want: 400}))
	r, _ := newTestRoot(t, 300, 200, sv)
	rc := w.WidgetBase().WindowRect()
	y := rc.Y - (200 - show)
	if top {
		y = rc.Y + rc.H - show
	}
	sv.ScrollTo(gfx.Point{Y: y})
	r.Layout()
	return r, sv
}

// visible is a point in the middle of w's part inside the 200 high window.
func visible(w Widget) gfx.Point {
	rc := w.WidgetBase().WindowRect()
	return gfx.Point{X: rc.X + 20, Y: (max(rc.Y, 0) + min(rc.Y+rc.H, 200)) / 2}
}

func unmoved(t *testing.T, sv *ScrollView, was gfx.Point) {
	t.Helper()
	if got := sv.Offset(); got != was {
		t.Errorf("the content moved: offset %v, was %v", got, was)
	}
}

func TestPressOnCutControlClicks(t *testing.T) {
	for _, top := range []bool{false, true} {
		var sw *Switch
		var b *Button
		n := 0
		sw = NewSwitch("Wifi", func(bool) { n++ })
		b = NewButton("Go", func() { n++ })
		for _, w := range []Widget{sw, b} {
			t.Run(fmt.Sprintf("%T top=%v", w, top), func(t *testing.T) {
				n = 0
				r, sv := cutView(t, w, 10, top)
				was, p := sv.Offset(), visible(w)
				click(r, p.X, p.Y)
				if n != 1 {
					t.Errorf("activated %d times, want 1", n)
				}
				if r.Focus() != w {
					t.Errorf("focus is %T", r.Focus())
				}
				unmoved(t, sv, was)
			})
		}
	}
}

func TestPressOnCutListPicksRowUnderPointer(t *testing.T) {
	l := NewList(20, func(i int) string { return fmt.Sprint("row ", i) })
	l.RowHeight = 30
	r, sv := cutView(t, Column(l), 100, false)
	was := sv.Offset()
	rc := l.WindowRect()
	// The middle of the third row.
	click(r, rc.X+20, rc.Y+75)
	if got := l.Selected(); len(got) != 1 || got[0] != 2 {
		t.Errorf("selected %v, want [2] (list %v)", got, rc)
	}
	unmoved(t, sv, was)
}

func TestPressOnCutTextFieldPutsCaretThere(t *testing.T) {
	f := NewTextField("")
	f.SetText("abcdefghij")
	r, sv := cutView(t, f, 20, false)
	was := sv.Offset()
	x, y := f.textOrigin()
	rc := f.WindowRect()
	px := rc.X + x + caretX(f, 4)
	py := (rc.Y + 200) / 2
	want := f.ed.lay.Index(px-rc.X-x, py-rc.Y-y)
	click(r, px, py)
	if got := f.ed.caret; got != want || want != 4 {
		t.Errorf("caret at %d, want %d", got, want)
	}
	unmoved(t, sv, was)
}

func TestKeyboardAndProgramFocusStillScroll(t *testing.T) {
	for name, move := range map[string]func(*Root, Widget){
		"Tab":      func(r *Root, _ Widget) { press(r, window.KeyTab, 0) },
		"SetFocus": func(r *Root, w Widget) { r.SetFocus(w) },
	} {
		t.Run(name, func(t *testing.T) {
			b := NewButton("Go", nil)
			r, sv := cutView(t, b, 10, false)
			was := sv.Offset()
			move(r, b)
			r.Layout()
			if rc := b.WindowRect(); r.Focus() != Widget(b) || rc.Y+rc.H > 200 {
				t.Errorf("focus %T, rect %v, offset %v was %v", r.Focus(), rc, sv.Offset(), was)
			}
		})
	}
}

func TestPressOnCutSpinArrowKeepsContent(t *testing.T) {
	s := NewSpinBox(0, 10, 5, 1, nil)
	r, sv := cutView(t, s, 14, false)
	was := sv.Offset()
	up, _ := s.arrows()
	rc := s.WindowRect()
	click(r, rc.X+up.X+up.W/2, rc.Y+up.Y+up.H/2)
	if s.Value() != 6 {
		t.Errorf("value %v, want 6", s.Value())
	}
	if r.Focus() != Widget(s.field) {
		t.Errorf("focus is %T", r.Focus())
	}
	unmoved(t, sv, was)
}

func TestDoubleClickCellEditKeepsContent(t *testing.T) {
	tb := NewTable([]TableColumn{{Title: "A"}}, 3, func(row, col int) string { return "x" })
	tb.OnEdit = func(int, int, string) bool { return true }
	r, sv := cutView(t, tb, 200, false)
	rc := tb.List().WindowRect()
	// Leave the first row cut by the bottom edge.
	sv.ScrollTo(gfx.Point{Y: sv.Offset().Y + rc.Y - 190})
	r.Layout()
	was := sv.Offset()
	p := visible(tb.List())
	click(r, p.X, p.Y)
	click(r, p.X, p.Y)
	if row, _ := tb.EditingCell(); row != 0 {
		t.Fatalf("editing row %d, want 0", row)
	}
	unmoved(t, sv, was)
}

func TestPressOutsidePopupDoesNotScrollToOwner(t *testing.T) {
	b := NewButton("Go", nil)
	r, sv := cutView(t, b, 10, false)
	p := visible(b)
	click(r, p.X, p.Y)
	r.PopupMenu([]*MenuItem{{Label: "a"}}, gfx.Point{X: 200, Y: 20}, nil)
	r.Layout()
	was := sv.Offset()
	click(r, 20, 20) // closes the menu, which gives the focus back
	if r.Focus() != Widget(b) {
		t.Errorf("focus is %T", r.Focus())
	}
	unmoved(t, sv, was)
}

// caretX is where the caret before character i is, in text coordinates.
func caretX(f *TextField, i int) float64 {
	x, _, _ := f.ed.lay.Caret(i)
	return x
}

func TestDoubleClickShortcutRowKeepsContent(t *testing.T) {
	e := NewShortcutEditor(NewKeymap(NewAction("save", "Save", func() {})))
	r, sv := cutView(t, e, 200, false)
	rc := e.table.List().WindowRect()
	// Leave the first row cut by the top edge, the editor's top above it.
	sv.ScrollTo(gfx.Point{Y: sv.Offset().Y + rc.Y + 10})
	r.Layout()
	was := sv.Offset()
	p := gfx.Point{X: rc.X + 20, Y: 8}
	click(r, p.X, p.Y)
	click(r, p.X, p.Y)
	if r.Focus() != Widget(e.rec) {
		t.Fatalf("focus is %T, want the recorder", r.Focus())
	}
	unmoved(t, sv, was)
}

// Typing after a press shows the caret of a cut-off text widget, once.
func TestTypingAfterPressShowsCaret(t *testing.T) {
	area := NewTextArea()
	area.SetText(strings.Repeat("line\n", 40)) // taller than the view
	for name, w := range map[string]Widget{"field": NewTextField(""), "area": area} {
		for _, top := range []bool{false, true} {
			r, sv := cutView(t, w, 6, top)
			was := sv.Offset()
			at := visible(w)
			click(r, at.X, at.Y)
			r.Handle(window.KeyEvent{Key: window.KeyLeftShift, Pressed: true})
			unmoved(t, sv, was)
			r.Handle(window.TextEvent{Text: "x"})
			r.Layout()
			c := w.(interface{ CaretRect() gfx.Rect }).CaretRect()
			if c.Y < 0 || c.Y+c.H > 200 {
				t.Errorf("%s, top %v: caret at %v, out of the window", name, top, c)
			}
			// Scrolled away by the user, it stays there.
			sv.ScrollTo(gfx.Point{})
			r.Handle(window.TextEvent{Text: "y"})
			unmoved(t, sv, gfx.Point{})
		}
	}
}

// Before the text widget has handled what was typed, its caret can be far
// outside it, where its own text is scrolled away.
func TestTypingAfterPressKeepsScrolledEditor(t *testing.T) {
	area, code := NewTextArea(), NewCodeEditor()
	text := strings.Repeat("line\n", 300)
	area.SetText(text)
	code.SetText(text)
	for name, e := range map[string]struct {
		w Widget
		s *scrollState
	}{"area": {area, &area.s}, "code": {code, &code.s}} {
		box := WithSize(e.w, 250, 120)
		r, sv := cutView(t, box, 110, false)
		at := visible(box)
		click(r, at.X, at.Y)
		c := e.w.(interface{ CaretRect() gfx.Rect })
		if e.s.off.Y < 1000 { // the text's other end
			e.s.setOffset(gfx.Point{Y: 3000})
		} else {
			e.s.setOffset(gfx.Point{})
		}
		if y := c.CaretRect().Y; y > -1000 && y < 1000 {
			t.Fatalf("%s: the text did not scroll, caret at %v", name, y)
		}
		r.Handle(window.TextEvent{Text: "x"})
		r.Layout()
		if cr := c.CaretRect(); cr.Y < 0 || cr.Y+cr.H > 200 {
			t.Errorf("%s: caret at %v, out of the window, offset %v", name, cr, sv.Offset())
		}
	}
}

// What does not type does not scroll, and leaves the scroll to the caret
// for the typing after it.
func TestOnlyTypingAfterPressScrolls(t *testing.T) {
	f := NewTextField("")
	f.SetText("abc")
	r, sv := cutView(t, f, 6, false)
	was := sv.Offset()
	at := visible(f)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: at.X, Y: at.Y})
	r.Frame()
	r.Handle(window.IMEEvent{CursorBegin: -1, CursorEnd: -1}) // as Wayland may answer the focus
	unmoved(t, sv, was)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: at.X, Y: at.Y})
	for _, k := range []window.KeyEvent{
		{Key: window.KeyC, Mods: window.ModCtrl}, {Key: window.KeyEscape}, {Key: window.KeyF5}, {Key: window.KeyLeftShift},
	} {
		k.Pressed = true
		r.Handle(k)
		unmoved(t, sv, was)
	}
	r.Handle(window.KeyEvent{Key: window.KeyBackspace, Pressed: true})
	if f.Text() == "abc" || sv.Offset() == was {
		t.Errorf("Backspace: text %q, offset still %v", f.Text(), was)
	}
}

func TestPressOnCutComboArrowKeepsContent(t *testing.T) {
	c := NewComboBox([]string{"a", "b"}, nil)
	r, sv := cutView(t, c, 10, false)
	was := sv.Offset()
	rc := c.WindowRect()
	click(r, rc.X+c.arrow().X+c.arrow().W/2, 195)
	if !c.IsOpen() {
		t.Error("the list did not open")
	}
	unmoved(t, sv, was)
}

// Typing shows the caret also where it does not move in the window: at
// the end of a long line or text, and while an input method composes.
func TestTypingWithStillCaretShowsIt(t *testing.T) {
	key := func(k window.Key) window.Event { return window.KeyEvent{Key: k, Pressed: true} }
	field := func(password bool) Widget {
		f := NewTextField("")
		if password {
			f = NewPasswordField("")
		}
		f.SetText(strings.Repeat("W", 150))
		return f
	}
	code := NewCodeEditor()
	code.SetText(strings.Repeat("\n", 300))
	preedit := window.IMEEvent{Preedit: "ni", CursorBegin: 2, CursorEnd: 2}
	for _, tc := range []struct {
		name string
		w    Widget
		end  window.Key // moves the caret there first
		ev   window.Event
	}{
		{"letter in a long field", field(false), window.KeyEnd, window.TextEvent{Text: "W"}},
		{"Backspace in a long field", field(false), window.KeyEnd, key(window.KeyBackspace)},
		{"letter in a long password", field(true), window.KeyEnd, window.TextEvent{Text: "W"}},
		{"Delete", field(false), window.KeyHome, key(window.KeyDelete)},
		{"replacing by an input method", field(false), window.KeyEnd, window.IMEEvent{DeleteBefore: 1, Commit: "M"}},
		{"composing in a field", NewTextField(""), 0, preedit},
		{"composing in an area", NewTextArea(), 0, preedit},
		{"composing in a code editor", NewCodeEditor(), 0, preedit},
		{"Enter in a code editor", code, window.KeyEnd, key(window.KeyEnter)},
	} {
		box := WithSize(tc.w, 250, 0)
		if tc.w == Widget(code) {
			box = WithSize(tc.w, 250, 120)
		}
		r, sv := cutView(t, box, 6, false)
		at := visible(box)
		click(r, at.X, at.Y)
		if tc.end != 0 {
			ev := window.KeyEvent{Key: tc.end, Pressed: true}
			if tc.w == Widget(code) {
				ev.Mods = window.ModCtrl
			}
			r.Handle(ev)
			cut := gfx.Point{Y: sv.Offset().Y - 60}
			sv.ScrollTo(cut)
			r.unshown = tc.w // as after a press at the caret
		}
		r.Frame()
		was := sv.Offset()
		r.Handle(tc.ev)
		r.Layout()
		if c := tc.w.(interface{ CaretRect() gfx.Rect }).CaretRect(); sv.Offset() == was || c.Y < 0 || c.Y+c.H > 200 {
			t.Errorf("%s: caret at %v, out of the window", tc.name, c)
		}
	}
}
