package widget

import (
	"fmt"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// swipeTouch puts finger id down at (x0, y0), takes it to (x1, y1) in
// ten steps and lifts it.
func swipeTouch(f *fingers, id int, x0, y0, x1, y1 float64) {
	f.down_(id, x0, y0)
	for i := 1; i <= 10; i++ {
		f.move(id, x0+(x1-x0)*float64(i)/10, y0+(y1-y0)*float64(i)/10)
	}
	f.up(id, x1, y1)
}

func tapTouch(f *fingers, id int, x, y float64) {
	f.down_(id, x, y)
	f.up(id, x, y)
}

// scrollPage is a scroll view of w with enough under it to scroll.
func scrollPage(w Widget) *ScrollView {
	col := Column(w)
	for range 20 {
		col.Add(WithSize(NewLabel("x"), 100, 50))
	}
	return NewScrollView(col.WithGap(0))
}

// pointIn is the point of w a fraction fx across and fy down.
func pointIn(w Widget, fx, fy float64) (float64, float64) {
	r := w.WidgetBase().WindowRect()
	return r.X + r.W*fx, r.Y + r.H*fy
}

// A swipe that scrolls a list, grid or table selects nothing and calls
// nothing; a tap still does.
func TestTouchSwipeSelectsNothing(t *testing.T) {
	t.Run("list", func(t *testing.T) {
		sel := 0
		l := NewList(100, func(i int) string { return fmt.Sprint("row ", i) })
		l.OnSelect = func() { sel++ }
		r, _ := newTestRoot(t, 300, 300, l)
		f := &fingers{r: r}
		swipeTouch(f, 1, 50, 200, 50, 50)
		if sel != 0 || len(l.Selected()) != 0 {
			t.Errorf("a swipe selected %v (%d OnSelect)", l.Selected(), sel)
		}
		if l.s.off.Y < 100 {
			t.Errorf("the swipe scrolled to %v", l.s.off.Y)
		}
		tapTouch(f, 2, 50, 100)
		if sel != 1 || len(l.Selected()) != 1 {
			t.Errorf("a tap selected %v (%d OnSelect)", l.Selected(), sel)
		}
	})
	t.Run("grid", func(t *testing.T) {
		g := NewGridView(200, func(i int) string { return "t" })
		g.Multi = true
		r, _ := newTestRoot(t, 300, 300, g)
		f := &fingers{r: r}
		swipeTouch(f, 1, 50, 50, 50, 200) // pulled down at the top
		if len(g.Selected()) != 0 {
			t.Errorf("a pull at the top selected %v", g.Selected())
		}
		swipeTouch(f, 2, 50, 200, 50, 50)
		if len(g.Selected()) != 0 || g.s.off.Y < 100 {
			t.Errorf("a swipe selected %v, scrolled to %v", g.Selected(), g.s.off.Y)
		}
		r.stopGlide()
		g.s.jump(gfx.Point{})
		r.Layout()
		tapTouch(f, 3, 50, 50)
		if len(g.Selected()) != 1 {
			t.Errorf("a tap selected %v", g.Selected())
		}
	})
}

// A swipe that scrolls a page changes no value of a control it starts
// on; a tap does.
func TestTouchSwipeChangesNoControl(t *testing.T) {
	for _, tc := range []struct {
		name string
		make func(changed *int) Widget
		fx   float64
	}{
		{"segmented", func(n *int) Widget {
			return NewSegmentedControl(func(int) { *n++ }, "aaa", "bbb", "ccc")
		}, 0.8},
		{"slider", func(n *int) Widget { return NewSlider(0, 100, 0, func(float64) { *n++ }) }, 0.8},
		{"tabs", func(n *int) Widget {
			tabs := NewTabs()
			tabs.AddTab("one", NewLabel("1"))
			tabs.AddTab("two", NewLabel("2"))
			tabs.OnChange = func(int) { *n++ }
			return WithSize(tabs, 120, 80)
		}, 0.6},
		{"spin", func(n *int) Widget { return NewSpinBox(0, 100, 1, 5, func(float64) { *n++ }) }, 0.97},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := 0
			w := tc.make(&changed)
			sv := scrollPage(w)
			r, _ := newTestRoot(t, 300, 300, sv)
			x, y := pointIn(w, tc.fx, 0.5)
			if tc.name == "tabs" {
				x = w.WidgetBase().WindowRect().X + 60
				y = w.WidgetBase().WindowRect().Y + 8 // the headers
			}
			if tc.name == "spin" {
				x = w.WidgetBase().WindowRect().X + w.WidgetBase().WindowRect().W - 18 // clear of the scroll bar
				y = w.WidgetBase().WindowRect().Y + 6 // the up arrow
			}
			f := &fingers{r: r}
			swipeTouch(f, 1, x, y+1, x, y-100)
			if changed != 0 {
				t.Errorf("a swipe changed the value %d times", changed)
			}
			if sv.s.off.Y < 50 {
				t.Errorf("the swipe scrolled to %v", sv.s.off.Y)
			}
			r.stopGlide()
			sv.s.jump(gfx.Point{})
			r.Layout()
			tapTouch(f, 3, x, y)
			if changed != 1 {
				t.Errorf("a tap changed the value %d times", changed)
			}
		})
	}
}

// A finger that rests on a row before it scrolls, or lifts, is still a
// press; one that is taken over, or whose row is gone, is not.
func TestTouchHeldPress(t *testing.T) {
	setup := func(t *testing.T) (*Root, *List, *int, *time.Time) {
		sel := 0
		l := NewList(100, func(i int) string { return fmt.Sprint("row ", i) })
		l.OnSelect = func() { sel++ }
		r, _ := newTestRoot(t, 300, 300, l)
		now := time.Now()
		r.clock = func() time.Time { return now }
		return r, l, &sel, &now
	}
	t.Run("rest", func(t *testing.T) {
		r, _, sel, now := setup(t)
		f := &fingers{r: r}
		f.down_(1, 50, 100)
		if *sel != 0 {
			t.Error("selected as the finger went down")
		}
		*now = now.Add(200 * time.Millisecond)
		r.runTimers(*now)
		if *sel != 1 {
			t.Errorf("a resting finger selected %d times", *sel)
		}
		f.up(1, 50, 100)
		if *sel != 1 || r.buttons != 0 || r.capture != nil {
			t.Errorf("after the lift: %d selects, buttons %v", *sel, r.buttons)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		r, _, sel, now := setup(t)
		f := &fingers{r: r}
		f.down_(1, 50, 100)
		r.Handle(window.TouchEvent{Kind: window.TouchCancel, ID: 1, X: 50, Y: 100})
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: 50, Y: 100})
		r.Handle(window.PointerEvent{Kind: window.PointerLeave, X: 50, Y: 100})
		*now = now.Add(time.Second)
		r.runTimers(*now)
		if *sel != 0 || r.buttons != 0 || r.capture != nil {
			t.Errorf("cancelled: %d selects, buttons %v", *sel, r.buttons)
		}
	})
	t.Run("second finger", func(t *testing.T) {
		r, _, sel, now := setup(t)
		f := &fingers{r: r}
		f.down_(1, 50, 100)
		f.down_(2, 150, 100)
		*now = now.Add(time.Second)
		r.runTimers(*now)
		f.up(1, 50, 100)
		f.up(2, 150, 100)
		if *sel != 0 || r.buttons != 0 || r.capture != nil {
			t.Errorf("two fingers: %d selects, buttons %v", *sel, r.buttons)
		}
	})
	t.Run("dialog under the finger", func(t *testing.T) {
		r, _, sel, _ := setup(t)
		pressed := 0
		f := &fingers{r: r}
		f.down_(1, 150, 150)
		b := NewButton("Delete everything", func() { pressed++ })
		r.Push(&Layer{Widget: WithSize(b, 300, 300), Modal: true})
		r.Layout()
		f.up(1, 150, 150)
		if *sel != 0 || pressed != 0 || r.buttons != 0 {
			t.Errorf("a dialog opened under the finger: %d selects, %d presses", *sel, pressed)
		}
	})
}

// What waits for the release anyway is pressed, and shows it, at once.
func TestTouchButtonPressedAtOnce(t *testing.T) {
	b := NewButton("b", nil)
	sv := scrollPage(b)
	r, _ := newTestRoot(t, 300, 300, sv)
	x, y := pointIn(b, 0.5, 0.5)
	f := &fingers{r: r}
	f.down_(1, x, y)
	if !b.pressed {
		t.Error("not pressed as the finger went down")
	}
	f.up(1, x, y)
}
