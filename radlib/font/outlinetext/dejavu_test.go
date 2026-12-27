package outlinetext

import (
	"fmt"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// Lettering that a program set in DejaVu Sans Condensed, for want of the
// drawing's font, is read with the shapes of that face.
func TestDejaVuCondensed(t *testing.T) {
	rz, err := New(&Options{MaxCapH: 40, MinCapH: 1, TouchEps: 0.03, NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	const em = 5.0
	for _, bold := range []int{0, 1} {
		f := rz.faces[rz.own+bold]
		for _, s := range []string{"Feeder to pump 7", "DC SIDE 400 V", "Cabo de 6 mm²"} {
			polys, _ := setIn(f, s, em)
			readsAs(t, rz, f.name, s, polys)
		}
	}
}

// setIn draws s with the glyphs of face f, from 100 on a baseline at 50,
// and returns where it ends.
func setIn(f *face, s string, em float64) (polys []Poly, x float64) {
	x = 100.0
	for _, r := range s {
		if r == ' ' {
			x += em * f.spaceAdv
			continue
		}
		g := f.byRune[string(r)]
		var rings [][]drawing.Point
		for _, rg := range g.rings {
			var out []drawing.Point
			for _, p := range rg {
				out = append(out, drawing.Point{X: x + em*p.X, Y: 50 + em*p.Y})
			}
			rings = append(rings, out)
		}
		// as convert does, a thin rectangle is a strip
		polys = append(polys, Poly{Rings: rings, Key: "k", Tag: len(polys), Strip: len(rings) == 1 && len(rings[0]) <= 5 && g.w() < 0.2})
		x += em * g.adv
	}
	return polys, x
}

// The two bars of a contact beside a word are not letters of it, and a
// symbol in the shape of no letter of the face takes its word with it: the
// wider bars of DejaVu reach each other, so that no space parts them.
func TestDejaVuBesideSymbols(t *testing.T) {
	rz, err := New(&Options{MaxCapH: 40, MinCapH: 1, TouchEps: 0.03, NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	const em = 5.0
	for _, bold := range []int{0, 1} {
		f := rz.faces[rz.own+bold]
		h := f.capH * em
		for _, gap := range []float64{.5, .9} {
			for _, tall := range []float64{1, 1.5} {
				for _, s := range []string{"Feeder to K12", "Cabo de INDEX"} {
					polys, x := setIn(f, s, em)
					y := 50 - (tall-1)*h/2
					for _, bx := range []float64{x + gap*h, x + (gap+.64)*h} {
						polys = append(polys, Poly{Rings: [][]drawing.Point{{{X: bx, Y: y}, {X: bx + .14*h, Y: y},
							{X: bx + .14*h, Y: y + tall*h}, {X: bx, Y: y + tall*h}}}, Key: "k", Tag: len(polys), Strip: true})
					}
					readsAs(t, rz, fmt.Sprintf("%s, bars %g beside, %g high", f.name, gap, tall), s, polys)
				}
			}
		}
		// a rail, two posts with a bar between them, fits no letter well:
		// the word it may belong to stays as drawn
		for _, gap := range []float64{.25, .5} {
			polys, x := setIn(f, "Feeder to PUMP", em)
			var rail []drawing.Point
			for _, p := range [][2]float64{{0, 0}, {.2, 0}, {.2, .4}, {.8, .4}, {.8, 0}, {1, 0},
				{1, 1}, {.8, 1}, {.8, .6}, {.2, .6}, {.2, 1}, {0, 1}} {
				rail = append(rail, drawing.Point{X: x + (gap+p[0])*h, Y: 50 + p[1]*h})
			}
			polys = append(polys, Poly{Rings: [][]drawing.Point{rail}, Key: "k", Tag: len(polys)})
			runs, err := rz.Recognize(polys)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range runs {
				if got := r.Text(); got != "Feeder to PUMP" && got != "Feeder to" {
					t.Errorf("%s, a rail %g beside: read %q", f.name, gap, got)
				}
			}
		}
	}
}

// Two bars at the end of a word that is spaced wide are letters of it.
func TestDejaVuSpacedBars(t *testing.T) {
	rz, err := New(&Options{MaxCapH: 40, MinCapH: 1, TouchEps: 0.03, NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	const em = 5.0
	for _, bold := range []int{0, 1} {
		f := rz.faces[rz.own+bold]
		for _, s := range []string{"wall", "bill", "llama"} {
			polys, _ := setIn(f, s, em)
			for i := range polys {
				for _, ring := range polys[i].Rings {
					for k := range ring {
						ring[k].X += float64(i) * 0.09 * em
					}
				}
			}
			readsAs(t, rz, f.name, s, polys)
		}
	}
}
