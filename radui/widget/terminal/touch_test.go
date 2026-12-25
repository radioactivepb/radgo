package terminal

import (
	"fmt"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// A finger swipes a terminal's scrollback, and selects nothing by it; a
// finger that goes sideways selects.
func TestTouchScrollsScrollback(t *testing.T) {
	o, h := newOutputH(t, nil, 400, 200)
	for i := range 200 {
		fmt.Fprintf(o, "line number %d of the output\n", i)
	}
	h.Frame()
	r := h.Root()
	drag := func(id int, x0, y0, x1, y1 float64) {
		r.Handle(window.TouchEvent{Kind: window.TouchDown, ID: id, X: x0, Y: y0})
		r.Handle(window.PointerEvent{Kind: window.PointerMove, X: x0, Y: y0})
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x0, Y: y0})
		for i := 1; i <= 10; i++ {
			x, y := x0+(x1-x0)*float64(i)/10, y0+(y1-y0)*float64(i)/10
			r.Handle(window.TouchEvent{Kind: window.TouchMove, ID: id, X: x, Y: y})
			r.Handle(window.PointerEvent{Kind: window.PointerMove, X: x, Y: y})
		}
		r.Handle(window.TouchEvent{Kind: window.TouchUp, ID: id, X: x1, Y: y1})
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: x1, Y: y1})
		r.Handle(window.PointerEvent{Kind: window.PointerLeave, X: x1, Y: y1})
		h.Frame()
	}
	drag(1, 100, 50, 100, 170) // down: back in the output
	if o.Following() || o.c.selectedText() != "" {
		t.Errorf("swipe: following %v, selected %q", o.Following(), o.c.selectedText())
	}
	drag(2, 20, 100, 220, 102)
	if o.c.selectedText() == "" {
		t.Error("a sideways finger selected nothing")
	}
}
