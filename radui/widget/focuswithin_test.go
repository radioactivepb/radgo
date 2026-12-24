package widget

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// watchBox is a container that records what FocusWithinChanged said.
type watchBox struct {
	Base
	got []bool
}

func (b *watchBox) Measure(c Constraints) Size { return Size{W: 100, H: 100} }
func (b *watchBox) Paint(*Painter)             {}
func (b *watchBox) Event(Event) bool           { return false }
func (b *watchBox) FocusWithinChanged(in bool) { b.got = append(b.got, in) }

func (b *watchBox) took() []bool {
	got := b.got
	b.got = nil
	return got
}

func TestFocusWithinWatcher(t *testing.T) {
	a, b, out := NewTextField(""), NewTextField(""), NewTextField("")
	box := &watchBox{}
	box.SetChildren(a, b)
	r, _ := newTestRoot(t, 300, 300, Column(box, out))
	frame := func() {
		t.Helper()
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	want := func(step string, w ...bool) {
		t.Helper()
		frame()
		if got := box.took(); !slices.Equal(got, w) {
			t.Errorf("%s: told %v, want %v", step, got, w)
		}
	}
	r.SetFocus(a)
	if len(box.got) != 0 {
		t.Error("told during the move, not at the next Frame")
	}
	want("focus in", true)
	r.SetFocus(b)
	want("focus moves inside")
	r.SetFocus(out)
	want("focus out", false)
	r.SetFocus(a)
	want("back", true)
	r.SetFocus(nil)
	want("cleared", false)

	// In and out between two frames.
	r.SetFocus(a)
	r.SetFocus(out)
	want("in and out in one frame", false)

	// A menu above takes the focus: the box hears nothing, and nothing
	// after it closes with the focus back where it was.
	r.SetFocus(a)
	want("in again", true)
	close := r.PopupMenuAt([]*MenuItem{{Label: "x"}}, box.WindowRect(), window.PopupBelow, nil)
	frame()
	r.Handle(window.KeyEvent{Key: window.KeyDown, Pressed: true})
	want("menu open")
	close()
	want("menu closed")
	if r.Focus() != Widget(a) {
		t.Fatalf("focus %T after the menu", r.Focus())
	}
	// The same, but the focus is elsewhere once the menu is gone.
	close = r.PopupMenuAt([]*MenuItem{{Label: "x"}}, box.WindowRect(), window.PopupBelow, nil)
	want("second menu open")
	close()
	r.SetFocus(out)
	want("menu closed, focus elsewhere", false)

	// A modal dialog clears the focus below it: not leaving either.
	r.SetFocus(a)
	want("in", true)
	l := &Layer{Widget: NewLabel("modal"), Modal: true, Center: true}
	r.Push(l)
	want("modal layer")
	r.Pop(l)
	want("modal gone")

	// Removing the focused widget is not leaving, until the focus moves.
	r.SetFocus(b)
	want("on b")
	box.Remove(b)
	want("b removed")
	r.SetFocus(nil)
	want("then a click on nothing", false)

	// A removed watcher is told nothing.
	r.SetFocus(a)
	want("in", true)
	r.SetContent(out)
	r.SetFocus(out)
	want("box removed")
}

// removeOnLeave removes another widget when the focus leaves it.
type removeOnLeave struct {
	watchBox
	drop func()
}

func (b *removeOnLeave) FocusWithinChanged(in bool) {
	b.watchBox.FocusWithinChanged(in)
	if !in {
		b.drop()
	}
}

// A watcher that the handler before it removed is told nothing.
func TestFocusWithinRemovedByHandler(t *testing.T) {
	a, b, out := NewTextField(""), NewTextField(""), NewTextField("")
	first, second := &removeOnLeave{}, &watchBox{}
	first.SetChildren(a)
	second.SetChildren(b)
	col := Column(first, second, out)
	first.drop = func() { col.Remove(second) }
	r, _ := newTestRoot(t, 300, 300, col)
	r.SetFocus(a)
	r.SetFocus(b)
	r.SetFocus(out)
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(first.got, []bool{false}) || len(second.got) != 0 {
		t.Errorf("told %v and %v", first.got, second.got)
	}
}
