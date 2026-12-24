package widget

import (
	"fmt"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/window"
)

// While something is dragged inside the window, a widget that comes under
// the pointer by scrolling or a new layout is not hovered and shows no
// tooltip. It is hovered once the drag is over.
func TestDragNoHover(t *testing.T) {
	for _, how := range []string{"wheel", "edge", "layout"} {
		t.Run(how, func(t *testing.T) {
			src := NewLabel("source")
			var under Widget
			if how == "edge" { // a drag held at a list's edge scrolls it
				l := NewList(100, func(i int) string { return fmt.Sprint("row ", i) })
				l.RowHeight = 30
				l.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragCopy }
				under = l
			} else {
				col := Column()
				for i := range 30 {
					b := NewButton(fmt.Sprint("b", i), nil)
					b.Tooltip = "tip"
					col.Add(b)
				}
				under = NewScrollView(col)
			}
			under.WidgetBase().Tooltip = "tip"
			r, _ := newTestRoot(t, 300, 300, Column(src, Grow(under, 1)))
			move(r, 5, 5)
			r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 5, Y: 5})
			if !r.BeginDrag(&Drag{Source: src, Label: "x"}) {
				t.Fatal("no drag")
			}
			move(r, 50, 290)
			r.Frame()
			switch how {
			case "wheel":
				r.Handle(window.ScrollEvent{X: 50, Y: 290, DY: 60, Precise: true})
			case "edge":
				for range 10 {
					time.Sleep(20 * time.Millisecond)
					r.Frame()
				}
				if under.(*List).s.off.Y == 0 {
					t.Fatal("setup: the list did not scroll")
				}
			case "layout":
				src.SetText("another text")
			}
			r.Frame()
			r.runTimers(time.Now().Add(2 * time.Second))
			if under.WidgetBase().Hovered() || r.tipLayer != nil {
				t.Errorf("during the drag: hovered %v, tooltip %v", under.WidgetBase().Hovered(), r.tipLayer != nil)
			}
			r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: 50, Y: 290})
			r.Frame()
			if !under.WidgetBase().Hovered() {
				t.Error("not hovered after the drop")
			}
		})
	}
}
