package widget

import (
	"fmt"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// copyHost is an agedHost that keeps its last frame, as Wayland does.
type copyHost struct{ *agedHost }

func (h copyHost) PreviousFrame() *gfx.Surface { return h.shown }

// Scrolling copies pixels: every frame matches a full repaint, and while
// a list scrolls only a small part of it is painted, at any buffer
// count, with and without the last frame kept, at whole and fractional
// scales. Offsets are whole device pixels, so at a fractional scale a
// move of any logical size copies too (3 logical pixels at 1.5 is 4.5
// device pixels, and the offset goes to the nearest whole one).
func TestScrollBlit(t *testing.T) {
	for _, tc := range []struct {
		buffers int
		keep    bool
		scale   float64
		copies  int // 1: scrolling copies; 0: it can't
	}{
		{1, false, 1, 1}, {2, false, 1, 0}, {2, true, 1, 1}, {3, true, 1, 1},
		{2, true, 2, 1}, {3, true, 1.5, 1}, {2, true, 1.25, 1}, {3, true, 1.75, 1}, {2, true, 2.25, 1},
		{1, false, 1.5, 1}, {2, false, 1.25, 0},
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

// A scroll view whose edge falls inside a device pixel: the pixel it
// shares with its neighbour is repainted after a scroll, whether the
// move could be copied or not.
func TestScrollBlitFractionalEdge(t *testing.T) {
	for _, tc := range []struct{ scale, left float64 }{
		{1.25, 7.7}, {1.5, 7.3}, {1.5, 7.7}, {1.75, 7.3}, {2.25, 7.3},
	} {
		scale := tc.scale
		t.Run(fmt.Sprint(tc.scale, " at ", tc.left), func(t *testing.T) {
			ah := newAgedHost(300, 240, 2)
			ah.scale = scale
			r := NewRoot(copyHost{ah}, testTheme(t, Light))
			var rows []Widget
			for i := 0; i < 60; i++ {
				// Full-width stripes, so every column of the view changes
				// as it scrolls.
				c := gfx.RGB(uint8(40*(i%5)), 90, 200)
				rows = append(rows, WithSize(&swatch{c: c}, 0, 7))
			}
			sv := NewScrollView(Column(rows...))
			sv.Grow = 1
			gap := func(w float64) Widget { g := WithSize(NewSpacer(), w, 0); g.Grow = 0; return g }
			r.SetContent(Row(gap(tc.left), sv, gap(9.1)))
			frame := func(what string) {
				t.Helper()
				if err := r.Frame(); err != nil {
					t.Fatal(err)
				}
				want := gfx.NewSurface(ah.shown.W, ah.shown.H)
				r.Paint(want)
				if n, at := diffPixels(ah.shown, want); n > 0 {
					t.Fatalf("%s: %d pixels differ from a full repaint, first at %s (painted %v)", what, n, at, r.lastRects)
				}
			}
			frame("start")
			frame("start")
			for i, dy := range []float64{4, 3, 8, -5, 12, 1, -4, 20} {
				sv.s.scrollBy(gfx.Point{Y: dy}, false)
				frame(fmt.Sprint("scroll ", i, " by ", dy))
			}
		})
	}
}

// swatch fills its rectangle with one colour.
type swatch struct {
	Base
	c gfx.Color
}

func (s *swatch) Measure(c Constraints) Size { return c.Clamp(Size{c.MaxW, 0}) }
func (s *swatch) Paint(p *Painter)           { p.Fill(s.Bounds(), s.c) }

// A TextArea without wrapping and a two-axis ScrollView, with both
// scroll bars showing, match a full repaint after every scroll, at whole
// and fractional scales and in both directions (#113: a vertical scroll
// copied the horizontal bar's top row up into the content, a 1 px
// stripe; a sideways one copied the vertical bar into it). Scrolls on
// both axes in one frame still merge into one copy rather than a
// repaint of the whole view.
func TestTwoAxisScrollRepaint(t *testing.T) {
	owners := []struct {
		name string
		make func() (Widget, *scrollState)
	}{
		{"TextArea", func() (Widget, *scrollState) {
			a := NewTextArea()
			a.SetWrap(false)
			var long string
			for i := 0; i < 80; i++ {
				long += fmt.Sprintf("line %d of the text area, long enough to scroll sideways %s\n", i, strings.Repeat("w", i%7*9))
			}
			a.SetText(long)
			a.Grow = 1
			return a, &a.s
		}},
		{"ScrollView", func() (Widget, *scrollState) {
			var rows []Widget
			for i := 0; i < 40; i++ {
				var cells []Widget
				for j := 0; j < 40; j++ {
					c := gfx.RGB(uint8(50*(i%5)), uint8(40*(j%6)), 200)
					cells = append(cells, WithSize(&swatch{c: c}, 23, 17))
				}
				rows = append(rows, Row(cells...))
			}
			sv := NewScrollView(Column(rows...))
			sv.SetAxes(true, true)
			sv.Grow = 1
			return sv, &sv.s
		}},
	}
	for _, o := range owners {
		for _, tc := range []struct {
			scale float64
			dir   Direction
		}{{1, DirLTR}, {1.5, DirLTR}, {2, DirLTR}, {1, DirRTL}, {1.5, DirRTL}, {2, DirRTL}} {
			t.Run(fmt.Sprint(o.name, " ", tc.scale, " ", tc.dir == DirRTL), func(t *testing.T) {
				ah := newAgedHost(400, 260, 1)
				ah.scale = tc.scale
				r := NewRoot(copyHost{ah}, testTheme(t, Light))
				r.SetDirection(tc.dir)
				w, s := o.make()
				r.SetContent(Padded(Pad(8), w))
				frame := func(what string) {
					t.Helper()
					if err := r.Frame(); err != nil {
						t.Fatal(err)
					}
					want := gfx.NewSurface(ah.shown.W, ah.shown.H)
					r.Paint(want)
					if n, at := diffPixels(ah.shown, want); n > 0 {
						t.Fatalf("%s: %d pixels differ from a full repaint, first at %s", what, n, at)
					}
				}
				painted := func() (a float64) {
					for _, rc := range r.lastRects {
						a += rc.W * rc.H
					}
					return a
				}
				frame("start")
				full := painted()
				if _, _, ok := s.thumb(2); !ok {
					t.Fatal("no horizontal scroll bar")
				}
				if _, _, ok := s.thumb(1); !ok {
					t.Fatal("no vertical scroll bar")
				}
				for i, d := range []gfx.Point{{Y: 13}, {Y: 40}, {X: 30}, {Y: -9}, {X: -12, Y: 7}, {X: 5}, {Y: 300}, {Y: -50}} {
					s.scrollBy(d, false)
					frame(fmt.Sprint("scroll ", i, " by ", d))
				}
				// A touchpad may send a vertical and a sideways move in
				// one frame: they share one copy area and merge.
				s.scrollBy(gfx.Point{Y: 5}, false)
				s.scrollBy(gfx.Point{X: 4}, false)
				frame("mixed-axis frame")
				if p := painted(); p > full/3 {
					t.Errorf("mixed-axis frame painted %.0f of %.0f: the moves did not merge into one copy", p, full)
				}
			})
		}
	}
}

// checkShown compares what the window shows with a full repaint.
func checkShown(t *testing.T, r *Root, h *agedHost, what string) {
	t.Helper()
	want := gfx.NewSurface(h.shown.W, h.shown.H)
	r.Paint(want)
	if n, at := diffPixels(h.shown, want); n > 0 {
		t.Fatalf("%s: %d pixels differ from a full repaint, first at %s", what, n, at)
	}
}

// Scrolling under the image of a drag held still does not copy the image
// with the rows.
func TestScrollUnderDragImage(t *testing.T) {
	h := newAgedHost(300, 200, 1)
	r := NewRoot(h, testTheme(t, Light))
	list := NewList(100, func(i int) string { return fmt.Sprint("row ", i) })
	r.SetContent(list)
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: 60, Y: 90})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 60, Y: 90})
	r.Frame()
	if !r.BeginDrag(&Drag{Label: "a dragged thing"}) {
		t.Fatal("no drag")
	}
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: 62, Y: 92})
	r.Invalidate()
	r.Frame()
	checkShown(t, r, h, "drag")
	list.s.scrollBy(gfx.Point{Y: 30}, false)
	r.Frame()
	checkShown(t, r, h, "scroll")
}

// A part of the content that is scrolled out, changed and scrolled back
// in before a frame is painted again.
func TestScrollBackInFrame(t *testing.T) {
	h := newAgedHost(300, 200, 1)
	r := NewRoot(h, testTheme(t, Light))
	var ws []Widget
	for i := range 40 {
		ws = append(ws, NewLabel(fmt.Sprint("label ", i)))
	}
	sv := NewScrollView(Column(ws...))
	r.SetContent(sv)
	r.Frame()
	sv.ScrollTo(gfx.Point{Y: 150})
	ws[1].(*Label).Color = gfx.RGB(255, 0, 0)
	ws[1].WidgetBase().Invalidate()
	sv.ScrollTo(gfx.Point{Y: 20})
	sv.ScrollTo(gfx.Point{})
	r.Frame()
	checkShown(t, r, h, "back")
}
