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
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// plainCanvas is a canvas that doesn't tell its clip: a Painter on it knows
// of no part that it could leave out.
type plainCanvas struct{ gfx.Canvas }

// markStyler colours and marks words.
type markStyler struct{}

func (markStyler) TextChanged(int, int, string) {}
func (markStyler) StyleLine(i int, line string) (out []TextStyle) {
	for at := 0; at+5 < len(line); at += 9 {
		s := TextStyle{Start: at, End: at + 5, Color: gfx.RGB(uint8(i*40), 90, 160)}
		switch (at + i) % 4 {
		case 0:
			s.Wavy = gfx.RGB(220, 30, 30)
		case 1:
			s.Underline = true
		case 2:
			s.Background = gfx.RGBA(250, 220, 90, 120)
		}
		out = append(out, s)
	}
	return out
}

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
		"uneven list": func() randomView {
			grown := map[int]float64{}
			l := NewList(200, nil)
			l.SetVariableHeight(true)
			l.MeasureRow = func(i int, _ float64) float64 { return 18 + float64(i%5)*7 + grown[i] }
			l.PaintRow = func(p *Painter, i int, r gfx.Rect, st RowState) {
				p.FillRound(r.Inset(1), 6, gfx.RGBA(uint8(i*30), 120, 200, 90))
				p.StrokeRound(r.Inset(1.5), 6, 1, gfx.RGB(90, 90, 90))
				p.DrawLayout(p.Theme.Body().Layout(fmt.Sprint("painted ", i), text.Options{}), r.X+8, r.Y+2, gfx.RGB(0, 0, 0))
			}
			return randomView{l, append(rows(l, 200), func() string {
				i := rng.IntN(200)
				grown[i] = float64(rng.IntN(40))
				l.RefreshRow(i)
				return fmt.Sprint("height of row ", i)
			})}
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
		"table": func() randomView {
			tb := NewTable([]TableColumn{{Title: "First column", Width: 150}, {Title: "Second", Width: 90}, {Title: "Third one", Width: 200}, {Title: "Fourth", Width: 120}},
				300, func(r, c int) string { return fmt.Sprintf("cell %d of row %d and more", c, r) })
			tb.ScrollSideways, tb.ReorderColumns, tb.List().Reorderable = true, true, rng.IntN(2) == 0
			tb.OnSort = func(int, bool) {}
			return randomView{tb, append(rows(tb.List(), 300),
				func() string { tb.ScrollToColumn(rng.IntN(4)); return "scroll to a column" },
				func() string { tb.SetSortColumn(rng.IntN(4), rng.IntN(2) == 0); return "sort" },
				func() string { tb.MoveColumn(rng.IntN(4), rng.IntN(4)); return "move a column" },
				func() string { tb.ShowColumn(1, rng.IntN(2) == 0); return "show a column" },
			)}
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
		"code": func() randomView {
			c := NewCodeEditor()
			c.SetText(strings.Repeat("func main() { // with a comment that makes it a long line\n\tprintln(1, 2, 3)\n}\n\n", 60))
			c.SetStyler(markStyler{})
			var folds []FoldRange
			var lenses []CodeLens
			var marks []GutterMark
			var hints []InlayHint
			for i := range 60 {
				folds = append(folds, FoldRange{Start: 4 * i, End: 4*i + 2})
				if i%3 == 0 {
					lenses = append(lenses, CodeLens{Line: 4 * i, Title: fmt.Sprint(i, " uses")})
					marks = append(marks, GutterMark{Line: 4*i + 1, Kind: GutterMarkKind(i % 4)})
					hints = append(hints, InlayHint{Offset: c.Buffer().LineStart(4*i+1) + 9, Text: "n:", PaddingRight: true, Leading: true})
				}
			}
			n := func() int { return rng.IntN(c.Buffer().Len() + 1) }
			line := func() int { return 4 * rng.IntN(60) }
			return randomView{c, []func() string{
				func() string { a, b := n(), n(); c.Select(a, b); return fmt.Sprint("select ", a, " ", b) },
				func() string { c.GoToLine(rng.IntN(240)); return "go to a line" },
				func() string { c.SetFoldRanges(folds); return "fold ranges" },
				func() string { l := line(); c.ToggleFold(l); return fmt.Sprint("fold ", l) },
				func() string { c.SetCodeLenses(lenses[:rng.IntN(len(lenses))]); return "lenses" },
				func() string { c.SetGutterMarks("x", marks[:rng.IntN(len(marks))]); return "marks" },
				func() string { c.SetInlayHints(hints[:rng.IntN(len(hints))]); return "hints" },
				func() string { c.MarkerColumn = !c.MarkerColumn; c.Relayout(); return "marker column" },
				func() string { c.InsertText([]string{"x", "\n", "{}", "wide text "}[rng.IntN(4)]); return "type" },
				func() string { c.Undo(); return "undo" },
				func() string { c.AddCursorBelow(); return "cursor below" },
				func() string {
					a := n()
					c.SetDecorations("d", []CodeDecoration{{Start: a, End: min(a+90, c.Buffer().Len()), WholeLine: rng.IntN(2) == 0, Style: TextStyle{Background: gfx.RGBA(120, 220, 120, 90)}}})
					return "decorate"
				},
			}}
		},
		"diff": func() randomView {
			d := NewDiffView()
			a := strings.Repeat("one line\nanother line that is longer\nthird\n", 40)
			d.SetTexts(a, strings.ReplaceAll(strings.Replace(a, "third", "3rd", 9), "one line\nanother", "another"), nil)
			return randomView{d, []func() string{
				func() string { on := rng.IntN(2) == 0; d.SetSideBySide(on); return fmt.Sprint("side by side ", on) },
				func() string { i := rng.IntN(5); d.SetCurrentChange(i); return fmt.Sprint("change ", i) },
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

// Widgets with many parts leave out those outside of what is painted. Whatever
// is done to them, each frame has the pixels of a repaint that leaves out
// nothing.
func TestPaintInViewRandom(t *testing.T) {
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
						r.Paint(plainCanvas{want})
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
