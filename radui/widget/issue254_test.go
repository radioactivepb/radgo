package widget

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/testutil"
)

// issue254Run scrolls a view in a window whose host keeps the last
// frame, and checks that every frame matches a full repaint. scrolls
// returns the moves to make; a nil prep is skipped. It returns the part
// of the view's area painted for the last scroll, 0 to 1.
func issue254Run(t *testing.T, w, h int, scale float64, content func() (c Widget, s *scrollState, prep func()), scrolls []gfx.Point) (painted float64) {
	t.Helper()
	for _, buffers := range []int{1, 2} {
		ah := newAgedHost(w, h, buffers)
		ah.scale = scale
		r := NewRoot(copyHost{ah}, testTheme(t, Light))
		c, s, prep := content()
		r.SetContent(c)
		if prep != nil {
			prep()
		}
		frame := func(what string) {
			t.Helper()
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
			want := gfx.NewSurface(ah.shown.W, ah.shown.H)
			r.Paint(want)
			if n, at := diffPixels(ah.shown, want); n > 0 {
				t.Fatalf("%d buffers, %s: %d pixels differ from a full repaint, first at %s (painted %v)", buffers, what, n, at, r.lastRects)
			}
		}
		for i := 0; i < 4; i++ {
			frame("start")
		}
		for i, d := range scrolls {
			before := s.off
			s.scrollBy(d, false)
			if s.off == before {
				t.Fatalf("scroll %d by %v did not move the view", i, d)
			}
			frame(fmt.Sprint("scroll ", i, " by ", d))
		}
		view := s.owner.WindowRect()
		painted = r.lastRects.clip(view).area() / (view.W * view.H)
	}
	return painted
}

func issue254Labels() []Widget {
	var l []Widget
	for i := 0; i < 60; i++ {
		l = append(l, NewLabel(fmt.Sprint("label ", i)))
	}
	return l
}

var issue254Scrolls = []gfx.Point{{Y: 40}, {Y: 3}, {Y: -17}, {Y: 200}, {Y: -1}, {Y: 9}}

// A scroll must not leave copies of widgets that are drawn in the
// scrolled view's area but are not in the view (#254), and still
// copies the rest of the view.
func TestIssue254ScrollCopyStrangers(t *testing.T) {
	cases := []struct {
		name    string
		content func() (Widget, *scrollState, func())
		scrolls []gfx.Point
		most    float64 // of the view, painted for the last scroll
	}{
		{"a button floating over the view", func() (Widget, *scrollState, func()) {
			sv := NewScrollView(Column(issue254Labels()...))
			fab := NewButton("FAB", nil)
			fab.AlignSelf = AlignEnd
			st := NewStack(sv, fab)
			st.Grow = 1
			return Column(st), &sv.s, nil
		}, issue254Scrolls, 0.4},
		{"a label under the view", func() (Widget, *scrollState, func()) {
			sv := NewScrollView(Column(issue254Labels()...))
			bg := NewLabel("WATERMARK WATERMARK")
			bg.AlignSelf = AlignCenter
			st := NewStack(bg, sv)
			st.Grow = 1
			return Column(st), &sv.s, nil
		}, issue254Scrolls, 0.4},
		{"a background under the whole view", func() (Widget, *scrollState, func()) {
			sv := NewScrollView(Column(issue254Labels()...))
			st := NewStack(&issue254Stripes{}, sv)
			st.Grow = 1
			return Column(st), &sv.s, nil
		}, issue254Scrolls, 1},
		{"a neighbour's focus ring", func() (Widget, *scrollState, func()) {
			b := NewButton("Focus me", nil)
			sv := NewScrollView(Column(issue254Labels()...))
			sv.Grow = 1
			col := Column(b, sv)
			col.Gap = 0
			return col, &sv.s, func() { b.Focus() }
		}, issue254Scrolls, 0.4},
		{"focus rings on every side of a list", func() (Widget, *scrollState, func()) {
			l := NewList(200, func(i int) string { return fmt.Sprint("row ", i) })
			l.Grow = 1
			left, right := NewTextArea(), NewButton("Right", nil)
			mid := Row(left, l, right)
			mid.Gap, mid.Grow = 0, 1
			below := NewTextField("below")
			col := Column(NewButton("Above", nil), mid, below)
			col.Gap = 0
			return col, &l.s, func() { below.Focus() }
		}, issue254Scrolls, 0.6},
		{"a button deep in a neighbour, over the view", func() (Widget, *scrollState, func()) {
			// The row is 20 high and does not clip: its button hangs
			// out of it, over the view below.
			b := NewButton("Hangs", nil)
			row := WithSize(Row(WithSize(b, 0, 40)).WithAlign(AlignStart), 0, 20)
			sv := NewScrollView(Column(issue254Labels()...))
			sv.Grow = 1
			col := Column(row, sv)
			col.Gap = 0
			return col, &sv.s, nil
		}, issue254Scrolls, 0.5},
		{"the scroll bar of a view around a sideways view", func() (Widget, *scrollState, func()) {
			var cells []Widget
			for i := 0; i < 40; i++ {
				cells = append(cells, WithSize(&swatch{c: gfx.RGB(uint8(50*(i%5)), 120, uint8(60*(i%4)))}, 31, 60))
			}
			inner := NewScrollView(Row(cells...))
			inner.SetAxes(true, false)
			rows := issue254Labels()
			rows[2] = inner
			outer := NewScrollView(Column(rows...))
			outer.Grow = 1
			return Column(outer), &inner.s, func() { outer.s.scrollBy(gfx.Point{Y: 10}, false) }
		}, []gfx.Point{{X: 40}, {X: 3}, {X: -17}, {X: 200}, {X: -1}, {X: 9}}, 0.4},
		{"a container that draws over the view", func() (Widget, *scrollState, func()) {
			sv := NewScrollView(Column(issue254Labels()...))
			over := &issue254Over{}
			over.SetChildren(sv)
			over.Grow = 1
			return Column(over), &sv.s, nil
		}, issue254Scrolls, 1},
		{"nothing but the view", func() (Widget, *scrollState, func()) {
			sv := NewScrollView(Column(issue254Labels()...))
			sv.Grow = 1
			return Column(sv).WithPadding(Pad(40)), &sv.s, nil
		}, issue254Scrolls, 0.15},
	}
	for i, c := range cases {
		scales := []float64{1, 1.5}
		if testing.Short() || testutil.RaceEnabled {
			scales = scales[i%2 : i%2+1] // one scale a case
		}
		for _, scale := range scales {
			t.Run(fmt.Sprint(c.name, " at ", scale), func(t *testing.T) {
				painted := issue254Run(t, 600, 450, scale, c.content, c.scrolls)
				t.Logf("the last scroll painted %.2f of the view", painted)
				if painted > c.most {
					t.Errorf("the last scroll painted %.2f of the view, want at most %.2f: the rest is copied", painted, c.most)
				}
			})
		}
	}
}

// issue254Stripes paints a background that is not one colour.
type issue254Stripes struct{ Base }

func (s *issue254Stripes) Measure(c Constraints) Size { return c.Clamp(Size{c.MaxW, c.MaxH}) }
func (s *issue254Stripes) Paint(p *Painter) {
	for y := 0.0; y < s.rect.H; y += 10 {
		p.Fill(gfx.Rect{Y: y, W: s.rect.W, H: 5}, gfx.RGB(200, 220, 240))
	}
}

// issue254Over draws a line over its children (OverPainter).
type issue254Over struct{ Stack }

func (o *issue254Over) PaintOver(p *Painter) {
	p.Fill(gfx.Rect{X: 20, Y: o.rect.H / 2, W: o.rect.W - 40, H: 3}, gfx.RGB(200, 40, 40))
}

// Random windows of views with widgets over, under and beside them,
// scrolled and changed at random: every frame matches a full repaint.
func TestIssue254ScrollCopyRandom(t *testing.T) {
	seeds, steps := uint64(12), 40
	if testing.Short() || testutil.RaceEnabled {
		seeds, steps = 5, 24
	}
	for seed := uint64(0); seed < seeds; seed++ {
		for _, buffers := range []int{1, 3} {
			t.Run(fmt.Sprint(seed, "/", buffers), func(t *testing.T) {
				rng := rand.New(rand.NewPCG(seed, uint64(buffers)))
				scale := repaintScales[rng.IntN(len(repaintScales))]
				ah := newAgedHost(420, 320, buffers)
				ah.scale = scale
				r := NewRoot(copyHost{ah}, testTheme(t, Light))
				aligns := []Align{AlignStart, AlignCenter, AlignEnd}
				var views []*scrollState
				var focus []Widget
				var extras []Widget // shown and hidden at random
				// A view with, at random, widgets under and over it.
				view := func() Widget {
					var v Widget
					switch rng.IntN(3) {
					case 0:
						sv := NewScrollView(Column(issue254Labels()...))
						views = append(views, &sv.s)
						v = sv
					case 1:
						l := NewList(150, func(i int) string { return fmt.Sprint("row ", i) })
						views, focus = append(views, &l.s), append(focus, l)
						v = l
					default:
						a := NewTextArea()
						var long string
						for i := 0; i < 70; i++ {
							long += fmt.Sprintf("line %d of the text\n", i)
						}
						a.SetText(long)
						views, focus = append(views, &a.s), append(focus, a)
						v = a
					}
					var layers []Widget
					if rng.IntN(3) == 0 {
						under := NewLabel("UNDER UNDER")
						under.AlignSelf = aligns[rng.IntN(3)]
						layers, extras = append(layers, under), append(extras, under)
					}
					layers = append(layers, v)
					for n := rng.IntN(3); n > 0; n-- {
						over := NewButton(fmt.Sprint("over ", n), nil)
						over.AlignSelf = aligns[rng.IntN(3)]
						layers, focus, extras = append(layers, over), append(focus, over), append(extras, over)
					}
					st := NewStack(layers...)
					st.Grow = 1
					return st
				}
				beside := func() Widget {
					switch rng.IntN(3) {
					case 0:
						b := NewButton("beside", nil)
						focus = append(focus, b)
						return b
					case 1:
						f := NewTextField("beside")
						focus = append(focus, f)
						return f
					}
					return NewLabel("beside")
				}
				row := Row(beside(), view(), view(), beside())
				row.Gap, row.Grow = float64(rng.IntN(3)*4), 1
				col := Column(beside(), row, beside())
				col.Gap = float64(rng.IntN(3) * 4)
				r.SetContent(col)
				frame := func(what string) {
					t.Helper()
					if err := r.Frame(); err != nil {
						t.Fatal(err)
					}
					want := gfx.NewSurface(ah.shown.W, ah.shown.H)
					r.Paint(want)
					if n, at := diffPixels(ah.shown, want); n > 0 {
						t.Fatalf("scale %v, %s: %d pixels differ from a full repaint, first at %s (painted %v)", scale, what, n, at, r.lastRects)
					}
				}
				for i := 0; i < 4; i++ {
					frame("start")
				}
				scroll := func() string {
					s := views[rng.IntN(len(views))]
					d := gfx.Point{Y: float64(rng.IntN(121) - 60)}
					s.scrollBy(d, false)
					return fmt.Sprint("scroll by ", d.Y)
				}
				kinds := []func() string{
					scroll, scroll, scroll,
					func() string { return scroll() + ", " + scroll() },
					func() string {
						w := focus[rng.IntN(len(focus))]
						w.WidgetBase().Focus()
						return fmt.Sprintf("focus %T, %s", w, scroll())
					},
					func() string {
						what := scroll()
						w := focus[rng.IntN(len(focus))]
						w.WidgetBase().Focus()
						return fmt.Sprintf("%s, focus %T", what, w)
					},
					func() string {
						if len(extras) == 0 {
							return scroll()
						}
						w := extras[rng.IntN(len(extras))].WidgetBase()
						w.SetHidden(!w.Hidden())
						return fmt.Sprint("hidden ", w.Hidden(), ", ", scroll())
					},
				}
				for i := 0; i < steps; i++ {
					frame(fmt.Sprint("step ", i, ": ", kinds[rng.IntN(len(kinds))]()))
				}
			})
		}
	}
}
