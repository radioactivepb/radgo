package widget

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// randomView is a widget with many parts, and what can happen to it.
type randomView struct {
	w     Widget
	steps []func() string
}

func randomViews(rng *rand.Rand) map[string]func() randomView {
	rows := func(l *List, n int) []func() string {
		return []func() string{
			func() string { l.Select(rng.IntN(n)); return "select" },
			func() string { l.ScrollToRow(rng.IntN(n)); return "scroll to a row" },
			func() string { l.SetSelected([]int{rng.IntN(n), rng.IntN(n), rng.IntN(n)}); return "select three" },
			func() string { l.Refresh(); return "refresh" },
		}
	}
	return map[string]func() randomView{
		"list": func() randomView {
			l := NewList(300, func(i int) string { return fmt.Sprint("row ", i, " of the list") })
			l.Multi, l.Reorderable = true, rng.IntN(2) == 0
			l.SetSectionHeaders([]int{0, 7, 30, 31, 90})
			return randomView{l, append(rows(l, 300),
				func() string { l.RowHeight = float64(20 + rng.IntN(20)); l.Relayout(); return "row height" })}
		},
		"list of widgets": func() randomView {
			l := NewList(200, nil)
			l.RowHeight = 34
			l.SetSectionHeaders([]int{0, 5, 9, 40, 41})
			l.Row = func(i int, _ Widget) Widget {
				return Row(NewCheckbox("", nil), Grow(NewLabel(fmt.Sprint("row ", i)), 1), NewButton("Open", nil))
			}
			return randomView{l, rows(l, 200)}
		},
		"tree": func() randomView {
			var roots []int
			for i := range 100 {
				roots = append(roots, i)
			}
			tr := NewTree(roots, func(n int) []int {
				if n < 1000 && n%3 == 0 {
					return []int{n + 1000, n + 2000}
				}
				return nil
			}, func(n int) string { return fmt.Sprint("node ", n, " with a name") })
			tr.Checkable = true
			return randomView{tr, append(rows(&tr.List, 100),
				func() string {
					n := rng.IntN(34) * 3
					tr.SetExpanded(n, !tr.Expanded(n))
					return fmt.Sprint("expand ", n)
				},
				func() string { tr.SetChecked(rng.IntN(100), rng.IntN(2) == 0); return "check" },
			)}
		},
		"grid": func() randomView {
			g := NewGridView(400, func(i int) string { return fmt.Sprint("tile ", i) })
			g.Multi = true
			g.SetSections([]int{0, 13, 60})
			g.SectionTitle = func(s int) string { return fmt.Sprint("section ", s) }
			return randomView{g, []func() string{
				func() string { g.Select(rng.IntN(400)); return "select" },
				func() string { g.ScrollToTile(rng.IntN(400)); return "scroll to a tile" },
				func() string { g.TileHeight = float64(60 + rng.IntN(60)); g.Relayout(); return "tile height" },
			}}
		},
	}
}

// farPixels is diffPixels for more than the rounding of a shape's edge: a
// copied line of text lies at another sum of fractions than one that is drawn
// where it is.
func farPixels(a, b *gfx.Surface) (n int, first string) {
	for y := range a.H {
		p, q := a.Pix[y*a.Stride:][:a.W*4], b.Pix[y*b.Stride:][:a.W*4]
		if bytes.Equal(p, q) {
			continue
		}
		for i := range p {
			if d := int(p[i]) - int(q[i]); d > 8 || d < -8 {
				if n == 0 {
					first = fmt.Sprintf("(%d,%d)", i/4, y)
				}
				n++
			}
		}
	}
	return
}

// Whatever is done to a list, a tree or a grid, each frame, of which parts are
// copied from the one before, has the pixels of a full repaint.
func TestScrollCopyRandom(t *testing.T) {
	seeds, steps := uint64(4), 40
	if smallRuns() {
		seeds, steps = 2, 20
	}
	if s, err := strconv.Atoi(os.Getenv("RADUI_RAND_SEEDS")); err == nil {
		seeds = uint64(s)
	}
	themes := []*Theme{testTheme(t, Light), testTheme(t, Dark)}
	for name := range randomViews(nil) {
		t.Run(name, func(t *testing.T) {
			for seed := range seeds {
				rng := rand.New(rand.NewPCG(seed, 9))
				v := randomViews(rng)[name]()
				scale := repaintScales[rng.IntN(len(repaintScales))]
				ah := newAgedHost(420, 300, 1+rng.IntN(3))
				ah.scale = scale
				var host Host = ah
				if rng.IntN(3) > 0 {
					host = copyHost{ah}
				}
				r := NewRoot(host, themes[0])
				now := time.Unix(1e9, 0)
				r.clock = func() time.Time { return now }
				r.SetContent(Column(NewLabel("above"), Grow(v.w, 1)).WithPadding(Pad(7)))
				if rng.IntN(4) == 0 {
					r.SetDirection(DirRTL)
				}
				at := func() (x, y float64) {
					b := v.w.WidgetBase().WindowRect()
					return b.X + rng.Float64()*b.W, b.Y + rng.Float64()*b.H
				}
				held := false
				all := append([]func() string{
					func() string { x, y := at(); move(r, x, y); return fmt.Sprintf("move %.1f,%.1f", x, y) },
					func() string { x, y := at(); click(r, x, y); return fmt.Sprintf("click %.1f,%.1f", x, y) },
					func() string {
						k := rng.IntN(2)
						r.SetTheme(themes[k])
						return fmt.Sprint("theme ", k)
					},
					func() string { // and the next one lets go
						x, y := at()
						held = !held
						r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: held, X: x, Y: y})
						x, y = at()
						move(r, x, y)
						return fmt.Sprintf("held %v, to %.1f,%.1f", held, x, y)
					},
					func() string {
						f := rng.IntN(2) == 0
						r.Handle(window.FocusEvent{Focused: f})
						return fmt.Sprint("window focus ", f)
					},
					func() string {
						k := []window.Key{window.KeyDown, window.KeyUp, window.KeyPageDown, window.KeyPageUp, window.KeyEnd, window.KeyHome}[rng.IntN(6)]
						press(r, k, []window.Mods{0, window.ModShift}[rng.IntN(2)])
						return fmt.Sprint("key ", k)
					},
				}, v.steps...)
				scroll := func() string {
					x, y := at()
					e := window.ScrollEvent{X: x, Y: y, DY: float64(rng.IntN(9)-4) / 2}
					if rng.IntN(4) == 0 {
						e.DX = float64(rng.IntN(5) - 2)
					}
					r.Handle(e)
					return fmt.Sprint("scroll ", e.DX, " ", e.DY)
				}
				var did []string
				for i := range steps {
					what := "start"
					if i > 0 {
						what = scroll()
						if rng.IntN(2) == 0 {
							what = all[rng.IntN(len(all))]()
						}
						if rng.IntN(3) == 0 {
							what += ", " + scroll()
						}
					}
					did = append(did, what)
					for k := 0; k < 40 && (k == 0 || r.Deadline() == 0); k++ {
						now = now.Add(time.Second / 60)
						before := ah.presents
						if err := r.Frame(); err != nil {
							t.Fatal(err)
						}
						if ah.presents == before {
							continue
						}
						want := gfx.NewSurface(ah.shown.W, ah.shown.H)
						r.Paint(want)
						if n, at := farPixels(ah.shown, want); n > 0 {
							t.Fatalf("seed %d, scale %v, step %d, frame %d: %d pixels differ, first at %s (painted %v)\n%s",
								seed, scale, i, k, n, at, r.lastRects, strings.Join(did, "\n"))
						}
					}
				}
			}
		})
	}
}
