package widget

import (
	"fmt"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/window"
)

// What scrolls under a panning finger or an in-app drag leaves the hover
// and the tooltip alone; afterwards the hover is right again.
func TestScrollHoverHeld(t *testing.T) {
	buttons := func() ([]Widget, *ScrollView) {
		var kids []Widget
		for i := range 30 {
			b := NewButton(fmt.Sprint("b", i), nil)
			b.Tooltip = fmt.Sprint("tip ", i)
			kids = append(kids, WithSize(b, 100, 50))
		}
		return kids, NewScrollView(Column(kids...).WithGap(0))
	}
	hovered := func(kids []Widget) int {
		for i, k := range kids {
			if k.WidgetBase().Hovered() {
				return i
			}
		}
		return -1
	}
	t.Run("touch buttons", func(t *testing.T) {
		kids, sv := buttons()
		r, _ := newTestRoot(t, 200, 300, sv)
		f := &fingers{r: r}
		f.down_(1, 20, 225)
		r.Frame()
		for y := 205.0; y > 40; y -= 20 {
			f.move(1, 20, y)
			r.Frame()
			if h := hovered(kids); h != 4 {
				t.Errorf("finger at %v: button %d hovered, want 4", y, h)
			}
		}
		r.runTimers(time.Now().Add(2 * time.Second))
		if r.tipLayer != nil {
			t.Error("tooltip during the pan")
		}
		r.touch.lastAt = r.touch.lastAt.Add(-time.Second) // it rests before it lifts, or the content would glide on
		f.up(1, 20, 45)
		r.Frame()
		if h := hovered(kids); h != -1 {
			t.Errorf("after the pan: button %d hovered", h)
		}
		// the mouse still gets the feature
		move(r, 20, 25)
		r.Frame()
		h0 := hovered(kids)
		r.Handle(window.ScrollEvent{X: 20, Y: 25, DY: 10, Precise: true})
		r.Frame()
		if h := hovered(kids); h != h0+2 {
			t.Errorf("wheel: button %d hovered, want %d", h, h0+2)
		}
	})
	t.Run("touch list", func(t *testing.T) {
		for y0 := 200.0; y0 < 240; y0 += 3 {
			l := NewList(100, func(i int) string { return "row" })
			r, _ := newTestRoot(t, 200, 300, l)
			f := &fingers{r: r}
			f.down_(1, 20, y0)
			r.Frame()
			start := l.hoverRow
			for y := y0 - 20; y > 40; y -= 20 {
				f.move(1, 20, y)
				r.Frame()
				if l.hoverRow != start {
					t.Errorf("from %v, finger at %v: row %d lit, want %d", y0, y, l.hoverRow, start)
					break
				}
			}
			if l.s.off.Y == 0 {
				t.Fatal("no pan")
			}
		}
	})
	t.Run("drag buttons", func(t *testing.T) {
		kids, sv := buttons()
		src := NewLabel("source")
		r, _ := newTestRoot(t, 300, 300, Column(src, Grow(sv, 1)))
		move(r, 5, 5)
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 5, Y: 5})
		if !r.BeginDrag(&Drag{Source: src, Label: "x"}) {
			t.Fatal("no drag")
		}
		move(r, 20, 150)
		r.Frame()
		r.Handle(window.ScrollEvent{X: 20, Y: 150, DY: 10, Precise: true})
		r.Frame()
		r.runTimers(time.Now().Add(2 * time.Second))
		if h := hovered(kids); h != -1 || r.tipLayer != nil || sv.s.off.Y == 0 {
			t.Errorf("mid-drag: button %d hovered, tooltip %v, off %v", h, r.tipLayer != nil, sv.s.off.Y)
		}
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: 20, Y: 150})
		r.Frame()
		if h := hovered(kids); h < 0 || r.hitTest(r.pointer) != kids[h] {
			t.Errorf("after the drop: button %d hovered", h)
		}
	})
	t.Run("drag list edge", func(t *testing.T) {
		src := NewLabel("source")
		l := NewList(100, func(i int) string { return "row" })
		l.Tooltip = "list tip"
		l.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragCopy }
		r, _ := newTestRoot(t, 300, 300, Column(src, Grow(l, 1)))
		move(r, 5, 5)
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 5, Y: 5})
		if !r.BeginDrag(&Drag{Source: src, Label: "x"}) {
			t.Fatal("no drag")
		}
		move(r, 50, 290)
		r.Frame()
		for range 10 {
			time.Sleep(20 * time.Millisecond)
			r.Frame()
		}
		r.runTimers(time.Now().Add(2 * time.Second))
		if l.s.off.Y == 0 || l.Hovered() || r.tipLayer != nil {
			t.Errorf("off %v, hovered %v, tooltip %v", l.s.off.Y, l.Hovered(), r.tipLayer != nil)
		}
	})
}
