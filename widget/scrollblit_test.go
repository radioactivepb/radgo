package widget

import (
	"fmt"
	"testing"

	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/window"
)

// copyHost is an agedHost that keeps its last frame, as Wayland does.
type copyHost struct{ *agedHost }

func (h copyHost) PreviousFrame() *gfx.Surface { return h.shown }

// Scrolling copies pixels: every frame matches a full repaint, and while
// a list scrolls only a small part of it is painted, at any buffer
// count, with and without the last frame kept, at whole and fractional
// scales.
func TestScrollBlit(t *testing.T) {
	for _, tc := range []struct {
		buffers int
		keep    bool
		scale   float64
		copies  int // 1: scrolling copies; 0: it can't; -1: only whole-pixel moves (at 1.5, even ones)
	}{
		{1, false, 1, 1}, {2, false, 1, 0}, {2, true, 1, 1}, {3, true, 1, 1},
		{2, true, 2, 1}, {3, true, 1.5, -1},
	} {
		t.Run(fmt.Sprintf("%d buffers keep %v scale %v", tc.buffers, tc.keep, tc.scale), func(t *testing.T) {
			ah := newAgedHost(720, 350, tc.buffers)
			ah.scale = tc.scale
			var host Host = ah
			if tc.keep {
				host = copyHost{ah}
			}
			r := NewRoot(host, testTheme(t, Light))
			list := NewList(500, func(i int) string { return fmt.Sprint("row ", i, " some text to paint") })
			list.Grow = 1
			area := NewTextArea()
			var long string
			for i := 0; i < 80; i++ {
				long += fmt.Sprintf("line %d of the text area\n", i)
			}
			area.SetText(long)
			var labels []Widget
			for i := 0; i < 40; i++ {
				labels = append(labels, NewLabel(fmt.Sprint("label ", i)))
			}
			check := NewCheckbox("check", nil)
			labels[6] = check
			sv := NewScrollView(Column(labels...))
			sv.Grow = 1
			row := Row(list, area, sv)
			row.Grow = 1
			r.SetContent(Column(NewLabel("above"), row, NewLabel("below")).WithPadding(Pad(8)))
			frame := func(what string) {
				if err := r.Frame(); err != nil {
					t.Fatal(err)
				}
				want := gfx.NewSurface(ah.shown.W, ah.shown.H)
				r.Paint(want)
				if n, at := diffPixels(ah.shown, want); n > 0 {
					t.Fatalf("%s: %d pixels differ from a full repaint, first at %s (painted %v)", what, n, at, r.lastRects)
				}
			}
			for i := 0; i < 3; i++ {
				frame("start")
			}
			lr := list.WindowRect()
			small := 0
			for i, dy := range []float64{3, 10, 25, -7, 40, 1, -30, 12, 12, 12} {
				list.s.scrollBy(gfx.Point{Y: dy}, false)
				if i == 4 {
					area.s.scrollBy(gfx.Point{Y: 33}, false) // two views in one frame
				}
				if i == 2 {
					// A change inside a view, then a scroll in the same
					// frame: the change is repainted where it ends up.
					check.SetChecked(true)
					sv.s.scrollBy(gfx.Point{Y: 70}, false) // further than the damage margin
				}
				if i == 6 {
					list.Select(list.cursor + 1) // damage inside the view, then scroll again
					list.s.scrollBy(gfx.Point{Y: 5}, false)
				}
				frame(fmt.Sprint("scroll ", i))
				if r.lastRects.area() < lr.W*lr.H/2 {
					small++
				}
			}
			// Scroll 2 repaints the whole scroll view (moved past the
			// damage margin), 6 the whole list (selection, then scroll),
			// and 4 scrolls two views at once; the rest must copy.
			if tc.copies == 1 && small < 7 {
				t.Errorf("only %d of 10 scrolls painted less than half the list", small)
			}
			if tc.copies == 0 && small > 0 {
				t.Errorf("%d scrolls copied pixels where they can't", small)
			}
			// A layer over the list: scrolling under it repaints.
			r.PopupMenu([]*MenuItem{{Label: "menu"}}, gfx.Point{X: lr.X + 20, Y: lr.Y + 20}, nil)
			frame("menu")
			list.s.scrollBy(gfx.Point{Y: 9}, false)
			frame("scroll under a menu")
			r.Handle(window.KeyEvent{Key: window.KeyEscape, Pressed: true})
			frame("menu gone")
		})
	}
}
