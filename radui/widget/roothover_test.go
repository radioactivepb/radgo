package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// hoverBox is a widget with fixed places for its children that counts
// Enter and Leave and passes every pointer event to on.
type hoverBox struct {
	Base
	rects         []gfx.Rect
	enter, leave  int
	on            func(e *PointerEvent) bool
	wantW, wantHt float64
}

func newHoverBox(w, h float64) *hoverBox { return &hoverBox{wantW: w, wantHt: h} }

func (b *hoverBox) add(w Widget, r gfx.Rect) *hoverBox {
	b.rects = append(b.rects, r)
	b.Add(w)
	return b
}

func (b *hoverBox) Measure(c Constraints) Size { return c.Clamp(Size{b.wantW, b.wantHt}) }
func (b *hoverBox) Paint(*Painter)             {}
func (b *hoverBox) Arrange() {
	for i, c := range b.Children() {
		c.WidgetBase().SetRect(b.rects[i])
	}
}

func (b *hoverBox) Event(ev Event) bool {
	e, ok := ev.(*PointerEvent)
	if !ok {
		return false
	}
	switch e.Kind {
	case PointerEnter:
		b.enter++
	case PointerLeave:
		b.leave++
	}
	return b.on != nil && b.on(e)
}

// checkHover fails unless r.hover is the chain under the pointer and
// every box got as many Leaves as Enters, one fewer while hovered.
func checkHover(t *testing.T, r *Root, boxes ...*hoverBox) {
	t.Helper()
	want := chain(r.hitTest(r.pointer))
	if len(want) != len(r.hover) {
		t.Fatalf("hover chain has %d widgets, want %d", len(r.hover), len(want))
	}
	for i := range want {
		if want[i] != r.hover[i] {
			t.Errorf("hover chain %d is %T, want %T", i, r.hover[i], want[i])
		}
	}
	for i, b := range boxes {
		on := 0
		if b.Hovered() {
			on = 1
		}
		if b.enter-b.leave != on {
			t.Errorf("box %d: %d enters, %d leaves, hovered %v", i, b.enter, b.leave, b.Hovered())
		}
	}
}

// A pointer that leaves a widget for the one around it changes the
// tooltip, though no widget is entered.
func TestTooltipFollowsPointerToParent(t *testing.T) {
	in, out := newHoverBox(0, 0), newHoverBox(0, 0)
	in.Tooltip = "inner"
	out.add(in, gfx.Rect{X: 10, Y: 10, W: 20, H: 20})
	r, _ := newTestRoot(t, 100, 100, out)
	r.pointerMoved(gfx.Point{X: 15, Y: 15}, window.PointerMove)
	if r.tipFor != Widget(in) {
		t.Fatal("no tooltip waiting for the inner widget")
	}
	r.pointerMoved(gfx.Point{X: 50, Y: 50}, window.PointerMove)
	if r.tipFor != nil || r.tipTimer != nil {
		t.Error("the inner widget's tooltip still waits after the pointer left it")
	}
	out.Tooltip = "outer"
	r.pointerMoved(gfx.Point{X: 15, Y: 15}, window.PointerMove)
	r.pointerMoved(gfx.Point{X: 50, Y: 50}, window.PointerMove)
	if r.tipFor != Widget(out) {
		t.Error("the outer widget's tooltip does not wait once the pointer is on it alone")
	}
	checkHover(t, r, in, out)
}

// A Leave or Enter handler may close or open a layer, which updates the
// hover from inside the update that sent the event.
func TestHoverHandlerChangesLayers(t *testing.T) {
	at := func(x, y float64) func(Size, Size) gfx.Point {
		return func(Size, Size) gfx.Point { return gfx.Point{X: x, Y: y} }
	}
	t.Run("leave pops", func(t *testing.T) {
		content := newHoverBox(0, 0)
		r, _ := newTestRoot(t, 200, 200, content)
		in, panel := newHoverBox(0, 0), newHoverBox(80, 80)
		panel.add(in, gfx.Rect{W: 80, H: 80})
		l := &Layer{Widget: panel, Place: at(0, 0)}
		in.on = func(e *PointerEvent) bool {
			if e.Kind == PointerLeave {
				r.Pop(l)
			}
			return false
		}
		r.Push(l)
		r.Layout()
		r.pointerMoved(gfx.Point{X: 20, Y: 20}, window.PointerMove)
		r.pointerMoved(gfx.Point{X: 150, Y: 150}, window.PointerMove)
		if len(r.Layers()) != 0 {
			t.Fatal("the layer is still shown")
		}
		checkHover(t, r, content)
	})
	t.Run("enter pushes", func(t *testing.T) {
		in, content := newHoverBox(0, 0), newHoverBox(0, 0)
		content.add(in, gfx.Rect{W: 200, H: 200})
		r, _ := newTestRoot(t, 200, 200, content)
		panel := newHoverBox(200, 200)
		content.on = func(e *PointerEvent) bool {
			if e.Kind == PointerEnter && len(r.Layers()) == 0 {
				r.Push(&Layer{Widget: panel, Place: at(0, 0)})
				r.Layout()
			}
			return false
		}
		r.pointerMoved(gfx.Point{X: 20, Y: 20}, window.PointerMove)
		checkHover(t, r, content, in, panel)
	})
	t.Run("enter removes", func(t *testing.T) {
		in, mid, content := newHoverBox(0, 0), newHoverBox(0, 0), newHoverBox(0, 0)
		mid.add(in, gfx.Rect{W: 200, H: 200})
		content.add(mid, gfx.Rect{W: 200, H: 200})
		r, _ := newTestRoot(t, 200, 200, content)
		mid.on = func(e *PointerEvent) bool {
			if e.Kind == PointerEnter {
				content.Remove(mid)
			}
			return false
		}
		r.pointerMoved(gfx.Point{X: 20, Y: 20}, window.PointerMove)
		r.Layout()
		if in.enter != 0 {
			t.Error("a widget out of the tree was entered")
		}
		checkHover(t, r, content)
	})
}

// Closing a popup the button went down on cancels the press, whose
// handler may pop layers, the one being popped included.
func TestPopFromPopHandler(t *testing.T) {
	for _, c := range []struct {
		name string
		pop  func(r *Root, below, l, above *Layer)
	}{
		{"the same layer", func(r *Root, _, l, _ *Layer) { r.Pop(l) }},
		{"one below", func(r *Root, below, _, _ *Layer) { r.Pop(below) }},
		{"one above", func(r *Root, _, _, above *Layer) { r.Pop(above) }},
		{"all", func(r *Root, below, l, above *Layer) { r.Pop(above); r.Pop(below); r.Pop(l) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, _, _ := newPopupRoot(t)
			r.SetContent(newHoverBox(0, 0))
			layer := func(x float64) (*Layer, *hoverBox) {
				b := newHoverBox(40, 40)
				l := &Layer{Widget: b, Anchor: gfx.Rect{X: x, Y: 10, W: 10, H: 10}, Side: window.PopupBelow}
				r.Push(l)
				r.Frame()
				if l.win == nil {
					t.Fatal("the layer has no popup")
				}
				return l, b
			}
			below, _ := layer(10)
			l, b := layer(100)
			above, _ := layer(200)
			cancelled := 0
			b.on = func(e *PointerEvent) bool {
				if e.Kind == PointerCancel {
					cancelled++
					c.pop(r, below, l, above)
				}
				return e.Kind == PointerDown
			}
			wr := b.WindowRect()
			p := gfx.Point{X: wr.X + 5, Y: wr.Y + 5}
			r.pointerMoved(p, window.PointerMove)
			r.buttonOn(l, p, window.ButtonLeft, true)
			if r.capture != Widget(b) {
				t.Fatal("the press was not captured")
			}
			r.Pop(l)
			if cancelled != 1 {
				t.Errorf("%d cancels, want 1", cancelled)
			}
			for _, x := range r.Layers() {
				if x == l {
					t.Error("the layer is still shown")
				}
			}
			r.Pop(above)
			r.Pop(below)
			if n := len(r.Layers()); n != 0 {
				t.Errorf("%d layers left", n)
			}
			r.Frame()
			checkHover(t, r)
		})
	}
}
