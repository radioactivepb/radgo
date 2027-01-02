package widget

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

func zoomDoc() *MarkdownView {
	var b strings.Builder
	for i := range 200 {
		fmt.Fprintf(&b, "Paragraph number %d of the document.\n\n", i)
	}
	return NewMarkdownView(b.String())
}

// docLine finds the text of paragraph n and returns its top and height in
// the window.
func docLine(t *testing.T, w Widget, n int) (y, h float64) {
	t.Helper()
	var find func(Widget) bool
	find = func(c Widget) bool {
		if tx, ok := c.(*RichText); ok && strings.Contains(tx.Text(), fmt.Sprintf("number %d of", n)) {
			r := tx.WindowRect()
			y, h = r.Y, r.H
			return true
		}
		for _, k := range c.WidgetBase().children {
			if find(k) {
				return true
			}
		}
		return false
	}
	if !find(w) {
		t.Fatalf("paragraph %d not found", n)
	}
	return y, h
}

func pinch(r *Root, y float64, scales ...float64) {
	send := func(kind window.GestureKind, s float64) {
		r.Handle(window.GestureEvent{Kind: kind, X: 200, Y: y, Scale: s})
		r.Frame()
	}
	send(window.GesturePinchBegin, 1)
	for _, s := range scales {
		send(window.GesturePinchUpdate, s)
	}
	send(window.GesturePinchEnd, scales[len(scales)-1])
}

func TestDocViewPinchZoom(t *testing.T) {
	d := zoomDoc()
	d.Zoomable = true
	sv := NewScrollView(d)
	r, _ := newTestRoot(t, 600, 400, sv)
	r.Frame()
	sv.ScrollTo(gfx.Point{Y: 600})
	r.Frame()
	// The paragraph a quarter of the way down stays under the fingers.
	var n int
	var y, h float64
	for n = 0; n < 200; n++ {
		if y, h = docLine(t, d, n); y+h > 100 {
			break
		}
	}
	at := y + h/2
	size := d.Theme().FontSize
	pinch(r, at, 1.2, 1.5, 2)
	if z := d.Zoom(); z != 2 {
		t.Fatalf("zoom %v, want 2", z)
	}
	if got := d.Theme().FontSize; got != 2*size {
		t.Errorf("font size %v, want %v", got, 2*size)
	}
	y2, h2 := docLine(t, d, n)
	if h2 < 1.5*h {
		t.Errorf("the paragraph is %v high, was %v", h2, h)
	}
	if mid := y2 + h2/2; math.Abs(mid-at) > h2/2 {
		t.Errorf("the paragraph under the pinch moved from %v to %v", at, mid)
	}
	// A second pinch starts from where the first ended, and the sizes
	// are held to 0.5 to 4.
	pinch(r, at, 0.5)
	if z := d.Zoom(); z != 1 {
		t.Errorf("zoom %v after halving, want 1", z)
	}
	if got := d.Theme().FontSize; got != size {
		t.Errorf("font size %v back at zoom 1, want %v", got, size)
	}
	pinch(r, at, 100)
	if z := d.Zoom(); z != maxDocZoom {
		t.Errorf("zoom %v, want %v", z, float64(maxDocZoom))
	}
	pinch(r, at, 0.001)
	if z := d.Zoom(); z != minDocZoom {
		t.Errorf("zoom %v, want %v", z, minDocZoom)
	}
}

func TestDocViewPinchOnlyWhenZoomable(t *testing.T) {
	d := zoomDoc()
	r, _ := newTestRoot(t, 600, 400, NewScrollView(d))
	var other int
	r.OnEvent = func(window.Event) { other++ }
	r.Frame()
	pinch(r, 100, 2)
	if d.Zoom() != 1 || other != 3 {
		t.Errorf("zoom %v, OnEvent got %d events; want 1 and 3", d.Zoom(), other)
	}
}

// The zoom is on top of the app's own theme, and SetZoom keeps the place.
func TestDocViewSetZoom(t *testing.T) {
	d := zoomDoc()
	d.SetThemeFunc(func(in *Theme) *Theme {
		n := *in
		n.FontSize = 20
		return &n
	})
	sv := NewScrollView(d)
	r, _ := newTestRoot(t, 600, 400, sv)
	r.Frame()
	d.SetZoom(1.5)
	r.Frame()
	if got := d.Theme().FontSize; got != 30 {
		t.Errorf("font size %v, want 30", got)
	}
	if got := sv.Offset().Y; got != 0 {
		t.Errorf("offset %v at the top of the document, want 0", got)
	}
	sv.ScrollTo(gfx.Point{Y: 2000})
	r.Frame()
	var n int
	var y float64
	for n = 0; n < 200; n++ {
		var h float64
		if y, h = docLine(t, d, n); y+h > 0 {
			break
		}
	}
	d.SetZoom(1)
	r.Frame()
	if y2, h2 := docLine(t, d, n); math.Abs(y2-y) > 15 || y2+h2 < 0 {
		t.Errorf("the paragraph at the top went from %v to %v", y, y2)
	}
	d.SetZoom(math.NaN())
	if d.Zoom() != 1 {
		t.Errorf("zoom %v after NaN", d.Zoom())
	}
}

func TestTouchPinchZoomsDocView(t *testing.T) {
	d := zoomDoc()
	d.Zoomable = true
	r, _ := newTestRoot(t, 600, 400, NewScrollView(d))
	r.Frame()
	f := &fingers{r: r}
	f.down_(1, 80, 100)
	f.down_(2, 120, 100)
	f.move(2, 140, 100)
	f.move(1, 60, 100) // the fingers are now twice as far apart
	f.up(2, 140, 100)
	f.up(1, 60, 100)
	if z := d.Zoom(); z != 2 {
		t.Errorf("zoom %v, want 2", z)
	}
}
