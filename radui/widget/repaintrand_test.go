package widget

import (
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

var repaintScales = []float64{1, 1.25, 1.5, 1.75, 2}

// randomRepaintTree builds a window of assorted widgets for the
// randomized repaint tests, and returns what the steps poke at.
type randomRepaintTree struct {
	buttons []*Button
	check   *Checkbox
	field   *TextField
	slider  *Slider
	list    *List
	label   *Label
	focus   []Widget
}

func newRandomRepaintTree(r *Root) *randomRepaintTree {
	t := &randomRepaintTree{}
	for i := 0; i < 5; i++ {
		b := NewButton(fmt.Sprint("Button ", i), nil)
		if i == 2 {
			b.Kind = ButtonPrimary
		}
		t.buttons = append(t.buttons, b)
	}
	t.check = NewCheckbox("Check", nil)
	t.field = NewTextField("Name")
	t.slider = NewSlider(0, 100, 30, nil)
	t.list = NewList(60, func(i int) string { return fmt.Sprint("row ", i) })
	t.list.Grow = 1
	t.label = NewLabel("A label")
	r.SetContent(Column(
		Row(t.buttons[0], t.buttons[1], t.buttons[2]),
		Row(t.check, t.buttons[3], t.label, t.buttons[4]),
		t.field, t.slider, t.list,
	).WithPadding(Pad(9)))
	t.focus = []Widget{t.buttons[0], t.buttons[1], t.buttons[2], t.buttons[3], t.buttons[4], t.check, t.field, t.slider, t.list}
	return t
}

// Repainting random device-aligned rectangles of a fully painted window
// gives the pixels of a full repaint, whatever widgets the edges cut.
func TestPartialRepaintRandomRegions(t *testing.T) {
	for _, scale := range repaintScales {
		t.Run(fmt.Sprint(scale), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(1, uint64(scale*100)))
			const W, H = 330, 260
			host := newTestHost(W, H)
			host.scale = scale
			r := NewRoot(host, testTheme(t, Light))
			tr := newRandomRepaintTree(r)
			tr.buttons[1].Focus()
			r.Layout()
			w, h := int(W*scale+0.5), int(H*scale+0.5)
			full := gfx.NewSurface(w, h)
			r.Paint(full)
			c := gfx.NewSurface(w, h)
			r.Paint(c)
			for i := 0; i < 150; i++ {
				x, y := rng.Float64()*W, rng.Float64()*H
				region := alignOut(gfx.Rect{X: x, Y: y, W: rng.Float64() * (W - x), H: rng.Float64() * (H - y)}, scale)
				r.paintRegion(c, region)
				if n, at := diffPixels(full, c); n > 0 {
					t.Fatalf("region %d %v: %d pixels differ from a full repaint, first at %s", i, region, n, at)
				}
			}
		})
	}
}

// Random changes to random widgets, each frame presented with damage
// into rotating buffers, always show what a full repaint shows.
func TestPartialRepaintRandomChanges(t *testing.T) {
	rounds := 60
	if smallRuns() {
		rounds = 20
	}
	for _, scale := range repaintScales {
		for _, buffers := range []int{1, 3} {
			t.Run(fmt.Sprintf("%v/%d", scale, buffers), func(t *testing.T) {
				rng := rand.New(rand.NewPCG(uint64(buffers), uint64(scale*100)))
				host := newAgedHost(330, 260, buffers)
				host.scale = scale
				r := NewRoot(host, testTheme(t, Light))
				now := time.Unix(1e9, 0)
				r.clock = func() time.Time { return now }
				tr := newRandomRepaintTree(r)
				pick := func() Widget { return tr.focus[rng.IntN(len(tr.focus))] }
				steps := []func() string{
					func() string {
						x, y := rng.Float64()*330, rng.Float64()*260
						move(r, x, y)
						return fmt.Sprintf("move %.1f,%.1f", x, y)
					},
					func() string {
						wr := pick().WidgetBase().WindowRect()
						x, y := wr.X+rng.Float64()*wr.W, wr.Y+rng.Float64()*wr.H
						click(r, x, y)
						return fmt.Sprintf("click %.1f,%.1f", x, y)
					},
					func() string {
						w := pick()
						w.WidgetBase().Focus()
						return fmt.Sprintf("focus %T", w)
					},
					func() string {
						tr.field.Focus()
						typeText(r, string(rune('a'+rng.IntN(26))))
						return "type"
					},
					func() string { press(r, window.KeyTab, 0); return "tab" },
					func() string {
						v := rng.Float64() * 100
						tr.slider.SetValue(v)
						return fmt.Sprintf("slider %.1f", v)
					},
					func() string { tr.check.SetChecked(!tr.check.Checked()); return "check" },
					func() string {
						i := rng.IntN(60)
						tr.list.Select(i)
						return fmt.Sprint("select ", i)
					},
					func() string {
						lr := tr.list.WindowRect()
						dy := float64(rng.IntN(7) - 3)
						r.Handle(window.ScrollEvent{X: lr.X + lr.W/2, Y: lr.Y + lr.H/2, DY: dy})
						return fmt.Sprint("scroll ", dy)
					},
					func() string {
						b := tr.buttons[rng.IntN(len(tr.buttons))]
						b.SetText(fmt.Sprint("B", rng.IntN(1000)))
						return "button text"
					},
					func() string {
						tr.label.SetText(fmt.Sprint("label ", rng.IntN(100000)))
						return "label text"
					},
					func() string {
						f := rng.IntN(2) == 0
						r.Handle(window.FocusEvent{Focused: f})
						return fmt.Sprint("window focus ", f)
					},
				}
				for i := 0; i < rounds; i++ {
					what := steps[rng.IntN(len(steps))]()
					for k := 0; k < 200 && (k == 0 || r.Deadline() == 0); k++ {
						now = now.Add(time.Second / 60)
						before := host.presents
						if err := r.Frame(); err != nil {
							t.Fatal(err)
						}
						if host.presents == before {
							continue
						}
						want := gfx.NewSurface(host.shown.W, host.shown.H)
						r.Paint(want)
						if n, at := diffPixels(host.shown, want); n > 0 {
							t.Fatalf("step %d (%s) frame %d: %d pixels differ from a full repaint, first at %s (repainted %v)",
								i, what, k, n, at, r.lastRects)
						}
					}
				}
			})
		}
	}
}
