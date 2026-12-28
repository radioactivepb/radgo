package outlinetext

import (
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// Letters set wider than the font are read at their own width, also where
// two of them touch, and the run says how wide they are.
func TestWideLettering(t *testing.T) {
	const s = "GRADED TRAPS, BRACED FRAME"
	for _, w := range []float64{1, 1.08, 0.9} {
		polys := outline(t, s, 2, 0, drawing.Point{X: 10, Y: 10})
		for _, p := range polys {
			for _, r := range p.Rings {
				for i := range r {
					r[i].X *= w
				}
			}
		}
		rz, err := New(&Options{MaxCapH: 15, MinCapH: 0.6, TouchEps: 0.03, NoSystemFonts: true})
		if err != nil {
			t.Fatal(err)
		}
		runs, err := rz.Recognize(polys)
		if err != nil {
			t.Fatal(err)
		}
		if len(runs) != 1 || runs[0].Text() != s {
			var got []string
			for _, r := range runs {
				got = append(got, r.Text())
			}
			t.Errorf("width %v: got %q", w, got)
			continue
		}
		// The bundled font also has a taller form, which is as good a match
		// for narrow letters.
		if got := runs[0].Width * runs[0].Size / 2; math.Abs(got-w) > 0.02 {
			t.Errorf("width %v: got width %v", w, got)
		}
	}
}

func TestSettleBars(t *testing.T) {
	for in, want := range map[string]string{
		"FIuid":    "Fluid",
		"ReIease":  "Release",
		"PlLOT":    "PILOT",
		"lTEM":     "ITEM",
		"FILLED":   "FILLED",
		"skiIl":    "skill",
		"In line":  "In line",
		"PIN I":    "PIN I",
		"1l":       "1l",
		"MAlN All": "MAIN All",
	} {
		var g []Glyph
		for _, r := range in {
			g = append(g, Glyph{Rune: string(r)})
		}
		settleBars(g)
		var b strings.Builder
		for _, q := range g {
			b.WriteString(q.Rune)
		}
		if b.String() != want {
			t.Errorf("%q: got %q, want %q", in, b.String(), want)
		}
	}
}
