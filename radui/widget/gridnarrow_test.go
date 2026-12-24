package widget

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

const gridHelp = "a long help text that has to wrap in its cell "

// fixedCell returns a widget of a fixed natural size.
func fixedCell(w, h float64) *Spacer { return WithSize(NewSpacer(), w, h) }

// TestGridNarrowWraps: text in a Form or Grid too wide for its parent wraps
// in its cell, below no other row, and nothing runs past the grid's edge.
func TestGridNarrowWraps(t *testing.T) {
	long := func() *Label { return NewParagraph(strings.Repeat(gridHelp, 6)) }
	hidden := long()
	hidden.SetHidden(true)
	weighted := func(g *Grid, w ...float64) *Grid { g.ColGrow = w; return g }
	padded := NewGrid(2, NewLabel("a"), long(), NewLabel("b"), long())
	padded.Padding, padded.ColGrow = Insets{Left: 5, Top: 6, Right: 17, Bottom: 8}, []float64{0, 1}
	for name, g := range map[string]*Grid{
		"form":          Form("A rather long field label", long(), "Name", NewTextField("x")),
		"margin":        Form("Label", WithMargin(long(), Insets{Left: 9, Right: 21, Top: 2, Bottom: 3})),
		"hidden":        Form("Label", hidden, "Other", long(), "Last", NewTextField("y")),
		"padding":       padded,
		"no weights":    NewGrid(2, NewLabel("a"), long(), NewLabel("b"), long()),
		"both wide":     NewGrid(2, long(), long(), NewLabel("c"), NewLabel("d")),
		"three columns": weighted(NewGrid(3, NewLabel("a"), long(), long(), NewLabel("b"), long(), NewLabel("c")), 0, 1, 2),
		"middle grows":  weighted(NewGrid(3, NewLabel("a"), long(), NewButton("Browse", nil)), 0, 1),
		"zero columns":  {},
	} {
		if name == "zero columns" {
			g.Add(long(), long())
		}
		for _, dir := range []Direction{DirLTR, DirRTL} {
			for _, w := range []int{400, 250} {
				t.Run(fmt.Sprint(name, dir, w), func(t *testing.T) {
					below := NewLabel("below")
					r, _ := newTestRoot(t, w, 2000, Column(g, below))
					r.SetDirection(dir)
					r.Layout()
					gr := g.WindowRect()
					if gr.W > float64(w) || below.WindowRect().Y < gr.Y+gr.H {
						t.Errorf("grid at %+v, %+v below it", gr, below.WindowRect())
					}
					var seen []gfx.Rect
					for _, c := range g.cells() {
						b := c.WidgetBase()
						cr := b.WindowRect()
						if cr.X < gr.X-1e-6 || cr.X+cr.W > gr.X+gr.W+1e-6 || cr.Y+cr.H > gr.Y+gr.H+1e-6 {
							t.Errorf("%T at %+v is outside the grid %+v", c, cr, gr)
						}
						for _, o := range seen {
							if in := o.Intersect(cr); in.W > 1e-6 && in.H > 1e-6 {
								t.Errorf("%T at %+v covers another at %+v", c, cr, o)
							}
						}
						seen = append(seen, cr)
						if l, ok := c.(*Label); ok && l.Wrap {
							if need := MeasureChild(l, Constraints{MaxW: cr.W, MaxH: Inf}).H; need > cr.H+1e-6 {
								t.Errorf("text %v high in a cell of %v", need, cr.H)
							}
						}
					}
				})
			}
		}
	}
}

// TestGridNarrowColumns: which columns give way, and by how much.
func TestGridNarrowColumns(t *testing.T) {
	for name, tc := range map[string]struct {
		w    int
		cols []float64 // the columns' natural widths
		grow []float64
		want []float64
	}{
		"fits":               {300, []float64{100, 180}, []float64{0, 1}, []float64{100, 190}},
		"fits exactly":       {290, []float64{100, 180}, nil, []float64{100, 180}},
		"growing gives way":  {300, []float64{100, 400}, []float64{0, 1}, []float64{100, 190}},
		"growing by weight":  {320, []float64{100, 400, 400}, []float64{0, 1, 3}, []float64{100, 50, 150}},
		"small growing kept": {320, []float64{100, 30, 400}, []float64{0, 1, 1}, []float64{100, 30, 170}},
		"widest gives way":   {320, []float64{60, 300, 200}, nil, []float64{60, 120, 120}},
		"growing keeps some": {300, []float64{400, 200}, []float64{0, 1}, []float64{210, 80}},
		"nothing left":       {60, []float64{400, 200}, []float64{0, 1}, []float64{25, 25}},
	} {
		t.Run(name, func(t *testing.T) {
			g := NewGrid(len(tc.cols))
			g.ColGap, g.ColGrow = 10, tc.grow
			for _, w := range tc.cols {
				g.Add(fixedCell(w, 20))
			}
			newTestRoot(t, tc.w, 100, Column(g))
			x := 0.0
			for i, c := range g.children {
				r := c.WidgetBase().rect
				if math.Abs(r.X-x) > 1e-6 || math.Abs(r.W-tc.want[i]) > 1e-6 {
					t.Errorf("column %d at %v, %v wide, want %v, %v wide", i, r.X, r.W, x, tc.want[i])
				}
				x += tc.want[i] + 10
			}
		})
	}
}

// TestGridFittingUnchanged: a grid that fits has each column as wide as its
// widest cell plus its share of the spare width, also at its own width, where
// rounding may leave it a hair too narrow.
func TestGridFittingUnchanged(t *testing.T) {
	for _, dir := range []Direction{DirLTR, DirRTL} {
		for _, grow := range [][]float64{nil, {0, 1}, {1, 0, 2}} {
			for _, w := range []float64{0, 350.3, 511.7} { // 0: the grid's own width
				t.Run(fmt.Sprint(dir, grow, w), func(t *testing.T) {
					hidden := fixedCell(900, 900)
					hidden.SetHidden(true)
					m := WithMargin(fixedCell(40.7, 21.1), Insets{Left: 1.3, Right: 2.9, Top: 4})
					g := NewGrid(3, fixedCell(61.3, 20.7), hidden, fixedCell(99.1, 33.3), fixedCell(17.9, 5.5), m, fixedCell(120.7, 10.1))
					g.ColGap, g.RowGap, g.ColGrow = 7.7, 3.3, grow
					g.Padding = Insets{Left: 5.1, Top: 6.3, Right: 7.9, Bottom: 8.7}
					box := Column(g).WithAlign(AlignStart)
					if w > 0 {
						box = Column(WithSize(g, w, 0)).WithAlign(AlignStart)
					}
					r, _ := newTestRoot(t, 600, 400, box)
					r.SetDirection(dir)
					r.Layout()
					want := []float64{max(61.3, 40.7+1.3+2.9), max(99.1, 120.7), 17.9}
					spare, sum := g.rect.W-g.Padding.H()-2*g.ColGap, 0.0
					for i, x := range want {
						spare -= x
						if i < len(grow) {
							sum += grow[i]
						}
					}
					if sum > 0 && spare > 0 {
						for i := range min(len(grow), len(want)) {
							want[i] += spare * grow[i] / sum
						}
					}
					if !slices.EqualFunc(g.colW, want, func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }) {
						t.Errorf("columns %v, want %v", g.colW, want)
					}
					if g.narrowColumns(g.rect.W-g.Padding.H()) != nil {
						t.Error("narrowed a grid that fits")
					}
				})
			}
		}
	}
}
