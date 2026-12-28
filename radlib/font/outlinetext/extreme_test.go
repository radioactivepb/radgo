package outlinetext

import (
	"context"
	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"math"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// The values issue #28 asks about, and their neighbours.
var extremes = []float64{
	1e-9, 1e9, -1e9, 1e-300, 1e-150, 1e150, 1e300, 5e-324, math.MaxFloat64,
	0, -1, math.NaN(), math.Inf(1), math.Inf(-1),
}

// Lettering at any scale, size or place, and recogniser options of any
// value, give an answer: no panic and no hang (#28, radlib's outlinetext
// panicked at an extreme scale). What is read there does not matter.
func TestRecognizeExtremeScales(t *testing.T) {
	for _, em := range []float64{5, 0.05} {
		base := outline(t, "K1 80°", em, 0, drawing.Point{X: 1, Y: 1})
		turned := outline(t, "SOV12", em, math.Pi/2, drawing.Point{X: 1, Y: 1})
		rz, err := New(&Options{NoSystemFonts: true, TouchEps: 0.03})
		if err != nil {
			t.Fatal(err)
		}
		run := func(name string, v float64, polys []Poly) {
			t.Helper()
			ctx, cancel := context.WithTimeout(context.Background(), testutil.Scale(30*time.Second))
			defer cancel()
			if _, err := rz.RecognizeContext(ctx, polys); err != nil {
				t.Errorf("%s %g (em %g): %v", name, v, em, err)
			}
		}
		for _, v := range extremes {
			for _, polys := range [][]Poly{base, turned} {
				run("scaled", v, scaled(polys, v))
				run("stretched across", v, mapped(polys, func(p drawing.Point) drawing.Point { p.X *= v; return p }))
				run("stretched up", v, mapped(polys, func(p drawing.Point) drawing.Point { p.Y *= v; return p }))
				run("moved", v, mapped(polys, func(p drawing.Point) drawing.Point { return drawing.Point{X: p.X + v, Y: p.Y + v} }))
				// Sound lettering beside a copy at the extreme.
				run("beside", v, append(append([]Poly(nil), polys...), scaled(polys, v)...))
			}
		}
	}
}

func TestExtremeOptions(t *testing.T) {
	for _, v := range []float64{1e-9, 1e9, -1, math.Inf(1), math.Inf(-1), math.NaN()} {
		for name, o := range map[string]Options{
			"MinScore":        {MinScore: v},
			"MaxCapH":         {MaxCapH: v},
			"MinCapH":         {MinCapH: v},
			"TouchEps":        {TouchEps: v},
			"MaxGapEm":        {MaxGapEm: v},
			"SpaceRatio":      {SpaceRatio: v},
			"ShapeTol":        {ShapeTol: v},
			"MaxPairSolidity": {MaxPairSolidity: v},
		} {
			o.NoSystemFonts = true
			rz, err := New(&o)
			if err != nil {
				continue // refused: NaN
			}
			for _, s := range []float64{1, 1e9} {
				ctx, cancel := context.WithTimeout(context.Background(), testutil.Scale(30*time.Second))
				if _, err := rz.RecognizeContext(ctx, scaled(outline(t, "TB6-L1", 5, 0, drawing.Point{}), s)); err != nil {
					t.Errorf("%s %g, scale %g: %v", name, v, s, err)
				}
				cancel()
			}
		}
	}
}

// mapped is polys with every point put through f.
func mapped(polys []Poly, f func(drawing.Point) drawing.Point) []Poly {
	out := scaled(polys, 1)
	for _, p := range out {
		for _, rg := range p.Rings {
			for i := range rg {
				rg[i] = f(rg[i])
			}
		}
	}
	return out
}
