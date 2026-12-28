package outlinetext

import (
	"math"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// A title in another typeface stays as drawn, though the page has too few
// letters to judge, and a number in the template font reads though it is of
// one size with a page of such lettering.
func TestLineJudgedByItself(t *testing.T) {
	rz, reg, _ := bundled(t)
	label := layout(reg, "GROUND BUS", 4, 0, drawing.Point{X: 10, Y: 100}, "k")
	for _, s := range []string{"FEEDER PLAN", "PUMPS #2 SPARE PARTS", "Gaskets"} {
		polys := append(layout(otherFace(reg), s, 9, 0, drawing.Point{X: 10, Y: 10}, "k"), label...)
		got := lineTexts(t, rz, polys)
		// The caller sees to letters on their own.
		got = slices.DeleteFunc(got, func(s string) bool { return len(s) == 1 })
		if !slices.Equal(got, []string{"GROUND BUS"}) {
			t.Errorf("%q in another typeface: read %q", s, got)
		}
	}
	polys := corpusPage(otherFace(reg), 5, 50)
	polys = append(polys, layout(reg, "12-345-A678", 5, 0, drawing.Point{X: 600, Y: 50}, "k")...)
	if got := lineTexts(t, rz, polys); !slices.Equal(got, []string{"12-345-A678"}) {
		t.Errorf("a number beside another typeface: read %q", got)
	}
}

// Lines of the template font pass as such on a plotter's grid, however few
// letters they have.
func TestStrayOwnLines(t *testing.T) {
	rz, reg, bold := bundled(t)
	for _, f := range []*face{reg, bold, reg.scaledX(0.85)} {
		for _, grid := range []float64{0.01, 0.02} {
			for _, s := range []string{"RESET", "M4 PUMP", "24VDC", "VALVE 27", "Drawing no.", "WATER TOWER", "K12 RUN"} {
				const em = 5
				polys := layout(f, s, em, 0, drawing.Point{X: 10.3, Y: 10.1}, "k")
				for _, p := range polys {
					for _, r := range p.Rings {
						for i := range r {
							q := grid * em
							r[i] = drawing.Point{X: math.Round(r[i].X/q) * q, Y: math.Round(r[i].Y/q) * q}
						}
					}
				}
				if got := lineTexts(t, rz, polys); !slices.Equal(got, []string{s}) {
					t.Errorf("%s on a grid of %v em: read %q, want %q", f.name, grid, got, s)
				}
			}
		}
	}
}

// Capitals set so narrow that some do not read at the font's own width
// read at theirs, and not as small letters.
func TestNarrowCapitals(t *testing.T) {
	rz, reg, _ := bundled(t)
	for _, k := range []float64{0.78, 0.82, 0.86} {
		for _, s := range []string{"MUSHROOM", "SPARES WASHER #1", "TOOL ROOM", "(3/4 HP)", "POWDER ROOM", "CARTS #3"} {
			if got := lineTexts(t, rz, layout(reg.scaledX(k), s, 3, 0, drawing.Point{X: 10, Y: 10}, "k")); !slices.Equal(got, []string{s}) {
				t.Errorf("%v wide: read %q, want %q", k, got, s)
			}
		}
	}
}

// An r and a t that touch are not an h.
func TestTouchingPair(t *testing.T) {
	rz, reg, _ := bundled(t)
	const em = 5
	for _, s := range []string{"sorted parts", "short report", "convert first", "aorta"} {
		var polys []Poly
		x, last := 10.0, ""
		for _, c := range s {
			r := string(c)
			if r == " " {
				x, last = x+reg.spaceAdv*em, r
				continue
			}
			if last == "r" && r == "t" {
				x -= 0.03 * em
			}
			polys = append(polys, layout(reg, r, em, 0, drawing.Point{X: x, Y: 10}, "k")...)
			x, last = x+reg.byRune[r].adv*em, r
		}
		if got := lineTexts(t, rz, polys); !slices.Equal(got, []string{s}) {
			t.Errorf("read %q, want %q", got, s)
		}
	}
}
