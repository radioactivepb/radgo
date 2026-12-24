package widget

import (
	"bytes"
	"fmt"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// scrollBy sends the wheel or touchpad at the pointer, where it rests.
func scrollBy(r *Root, p gfx.Point, dy float64) {
	r.Handle(window.ScrollEvent{X: p.X, Y: p.Y, DY: dy, Precise: true})
}

// A list scrolled under a still pointer highlights the row that is under it
// now, and paints what a full repaint would.
func TestListHoverFollowsScroll(t *testing.T) {
	for _, variable := range []bool{false, true} {
		l := NewList(100, func(i int) string { return fmt.Sprint("row ", i) })
		l.RowHeight = 30
		if variable {
			l.SetVariableHeight(true)
		}
		r, h := newTestRoot(t, 300, 300, Column(NewLabel("above"), Grow(l, 1)))
		wr := l.WindowRect()
		at := gfx.Point{X: 100, Y: wr.Y + 45}
		move(r, at.X, at.Y)
		r.Frame()
		if l.hoverRow != 1 {
			t.Fatalf("setup: highlight on row %d", l.hoverRow)
		}
		for _, steps := range [][]float64{{30}, {7, 11}, {200, -45}} {
			for _, dy := range steps {
				scrollBy(r, at, dy)
			}
			r.Frame()
			if want := l.rowAt(gfx.Point{X: 100, Y: 45}); l.hoverRow != want {
				t.Errorf("variable %v, scrolled by %v: highlight on row %d, the pointer is on row %d", variable, steps, l.hoverRow, want)
			}
			got := bytes.Clone(h.fb.Pix)
			r.damageAll()
			r.Invalidate()
			r.Frame()
			if !bytes.Equal(got, h.fb.Pix) {
				t.Errorf("variable %v, scrolled by %v: the picture differs from a full repaint", variable, steps)
			}
		}
		// The pointer is elsewhere: no highlight appears.
		move(r, 100, 3)
		l.ScrollToRow(60)
		r.Frame()
		if l.hoverRow != -1 {
			t.Errorf("variable %v: highlight on row %d with the pointer elsewhere", variable, l.hoverRow)
		}
	}
}

// Widgets scrolled under a still pointer are entered and left.
func TestScrollViewHoverFollowsScroll(t *testing.T) {
	col := Column().WithGap(0)
	var bs []*Button
	for i := range 40 {
		bs = append(bs, NewButton(fmt.Sprint("b", i), nil))
		col.Add(bs[i])
	}
	r, _ := newTestRoot(t, 300, 300, NewScrollView(col))
	at := gfx.Point{X: 100, Y: 15}
	move(r, at.X, at.Y)
	r.Frame()
	if !bs[0].Hovered() {
		t.Fatal("setup: the first button is not hovered")
	}
	scrollBy(r, at, 300)
	r.Frame()
	if bs[0].Hovered() {
		t.Error("the button that scrolled away is still hovered")
	}
	if b, ok := r.hitTest(at).(*Button); !ok || !b.Hovered() {
		t.Errorf("%v under the pointer is not hovered", b)
	}
	// While a button is held the hover stays with the press.
	b := r.hitTest(at).(*Button)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: at.X, Y: at.Y})
	scrollBy(r, at, 300)
	r.Frame()
	if !b.Hovered() {
		t.Error("the pressed button lost the hover")
	}
}

// hoverLabel shows its text only while it is hovered, which takes a new
// layout.
type hoverLabel struct{ Label }

func (l *hoverLabel) Event(e Event) bool {
	if p, ok := e.(*PointerEvent); ok {
		switch p.Kind {
		case PointerEnter:
			l.SetText("hovered\nhovered")
		case PointerLeave:
			l.SetText("x")
		}
	}
	return l.Label.Event(e)
}

// What a widget changes when it is entered or left by scrolling is laid out
// in the same frame, before it is painted.
func TestScrollHoverLaidOut(t *testing.T) {
	col := Column().WithGap(0)
	var ls []*hoverLabel
	for range 40 {
		l := &hoverLabel{Label: *NewLabel("x")}
		ls = append(ls, l)
		col.Add(WithSize(l, 0, 30))
	}
	r, _ := newTestRoot(t, 300, 300, NewScrollView(col))
	at := gfx.Point{X: 5, Y: 15}
	move(r, at.X, at.Y)
	r.Frame()
	if ls[0].Text() == "x" {
		t.Fatal("setup: the first label is not hovered")
	}
	scrollBy(r, at, 300)
	r.Frame()
	if l, ok := r.hitTest(at).(*hoverLabel); !ok || l == ls[0] || l.Text() == "x" || ls[0].Text() != "x" {
		t.Errorf("after scrolling: %T under the pointer, the first label says %q", r.hitTest(at), ls[0].Text())
	}
	if r.needLayout {
		t.Error("painted before what the hover changed was laid out")
	}
}
