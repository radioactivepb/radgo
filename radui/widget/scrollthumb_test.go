package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// A thumb is at least 24 long, but never longer than its track, so the
// bar of a very low or narrow view stays inside it (#138).
func TestScrollThumbInsideView(t *testing.T) {
	for _, n := range []float64{0, 3, 10, 16, 25, 28, 60, 400} {
		v := NewScrollView(NewLabel("x"))
		v.SetRect(gfx.Rect{W: n, H: n})
		s := &scrollState{owner: v.WidgetBase(), h: true, v: true, content: Size{W: 5000, H: 5000}, view: Size{W: n, H: n}}
		for _, off := range []float64{0, (5000 - n) / 2, 5000 - n} {
			s.off = gfx.Point{X: off, Y: off}
			for axis := range 2 {
				_, th, ok := s.thumb(axis + 1)
				if !ok {
					t.Fatalf("no bar on axis %d", axis+1)
				}
				at, l := th.Y, th.H
				if axis == 1 {
					at, l = th.X, th.W
				}
				if l < 0 || l > 0 && (at < 0 || at+l > n) {
					t.Errorf("view %v long, scrolled by %v: thumb at %v, %v long", n, off, at, l)
				}
			}
		}
	}
}
