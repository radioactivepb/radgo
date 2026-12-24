package outlinetext

import (
	"fmt"
	"math"
	"math/rand"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// circle is a ring of 48 points, run clockwise if cw.
func circle(x, y, r float64, cw bool) []drawing.Point {
	q := make([]drawing.Point, 48)
	for k := range q {
		a := 2 * math.Pi * float64(k) / 48
		if cw {
			a = -a
		}
		q[k] = drawing.Point{X: x + r*math.Cos(a), Y: y + r*math.Sin(a)}
	}
	return q
}

// band is a straight line of width w as a filled polygon.
func band(x0, y0, x1, y1, w float64) []drawing.Point {
	dx, dy := x1-x0, y1-y0
	l := math.Hypot(dx, dy)
	nx, ny := -dy/l*w/2, dx/l*w/2
	return []drawing.Point{{X: x0 - nx, Y: y0 - ny}, {X: x1 - nx, Y: y1 - ny}, {X: x1 + nx, Y: y1 + ny}, {X: x0 + nx, Y: y0 + ny}}
}

// Symbols of a wiring diagram plotted as filled shapes, whole or cut into
// pieces like the letters, are not text: h is their height, about that of
// the lettering, and w the pen.
func TestCutSymbolsStay(t *testing.T) {
	rz, err := New(&plotOpts)
	if err != nil {
		t.Fatal(err)
	}
	ringOf := func(x, y, r, w float64) [][]drawing.Point {
		return [][]drawing.Point{circle(x, y, r+w/2, false), circle(x, y, r-w/2, true)}
	}
	symbols := map[string]func(h, w float64) [][]drawing.Point{
		"junction dot": func(h, w float64) [][]drawing.Point { return [][]drawing.Point{circle(0, 0, h/2, false)} },
		"terminal":     func(h, w float64) [][]drawing.Point { return ringOf(0, 0, h/2, w) },
		"slotted screw": func(h, w float64) [][]drawing.Point {
			return append(ringOf(0, 0, h/2, w), band(-h*0.35, h*0.35, h*0.35, -h*0.35, 1.5*w))
		},
		"two-line screw": func(h, w float64) [][]drawing.Point {
			d := 0.12 * h
			return append(ringOf(0, 0, h/2, w), band(-h*0.3+d, h*0.3+d, h*0.3+d, -h*0.3+d, w), band(-h*0.3-d, h*0.3-d, h*0.3-d, -h*0.3-d, w))
		},
		"open contact": func(h, w float64) [][]drawing.Point {
			return [][]drawing.Point{band(-h/3, -h/2, -h/3, h/2, w), band(h/3, -h/2, h/3, h/2, w), band(-h, 0, -h/3, 0, w), band(h/3, 0, h, 0, w)}
		},
		"closed contact": func(h, w float64) [][]drawing.Point {
			return [][]drawing.Point{band(-h/3, -h/2, -h/3, h/2, w), band(h/3, -h/2, h/3, h/2, w), band(-h, 0, -h/3, 0, w), band(h/3, 0, h, 0, w), band(-h*0.6, -h*0.6, h*0.6, h*0.6, w)}
		},
		"ground": func(h, w float64) [][]drawing.Point {
			return [][]drawing.Point{band(-h/2, 0, h/2, 0, w), band(-h/3, -h/4, h/3, -h/4, w), band(-h/6, -h/2, h/6, -h/2, w), band(0, 0, 0, h, w)}
		},
		"arrowhead": func(h, w float64) [][]drawing.Point {
			return [][]drawing.Point{{{X: 0, Y: 0}, {X: h, Y: -h / 5}, {X: h, Y: h / 5}}}
		},
		"corner": func(h, w float64) [][]drawing.Point {
			return [][]drawing.Point{band(0, -w/2, 0, h, w), band(0, 0, 0.6*h, 0, w)}
		},
		"tee": func(h, w float64) [][]drawing.Point {
			return [][]drawing.Point{band(0, 0, 0, h, w), band(-0.4*h, h, 0.4*h, h, w)}
		},
		"crossing": func(h, w float64) [][]drawing.Point {
			return [][]drawing.Point{band(0, -h/2, 0, h/2, w), band(-h/2, 0, h/2, 0, w)}
		},
	}
	for name, sym := range symbols {
		for _, h := range []float64{4.5, 8, 14} {
			for _, w := range []float64{0.35, 0.7} {
				for _, cut := range []bool{false, true} {
					rings := putRings(sym(h, w), 1, 0, 50.3, 50.7, 0)
					var polys []Poly
					add := func(rg ...[]drawing.Point) {
						polys = append(polys, Poly{Rings: rg, Key: "k", Tag: len(polys), Strip: len(rg) == 1 && thin(rg[0], 1.5)})
					}
					if cut {
						c := cutter{grid: 0.06, rnd: rand.New(rand.NewSource(1))}
						// each line and circle is plotted, and cut, by itself
						for i := 0; i < len(rings); i++ {
							one := rings[i : i+1]
							if i+1 < len(rings) && len(rings[i]) == 48 && len(rings[i+1]) == 48 {
								one = rings[i : i+2]
								i++
							}
							for _, r := range c.cut(one) {
								if r = c.round(r); len(r) > 2 {
									add(r)
								}
							}
						}
					} else {
						for i := 0; i < len(rings); i++ {
							if i+1 < len(rings) && len(rings[i]) == 48 && len(rings[i+1]) == 48 {
								add(rings[i], rings[i+1])
								i++
								continue
							}
							add(rings[i])
						}
					}
					if got, _ := readAll(t, rz, polys); got != "" {
						t.Errorf("%s read as %q", fmt.Sprintf("%s, %g pt, pen %g, cut %v", name, h, w, cut), got)
					}
				}
			}
		}
	}
}

// A ring that is a circle is a symbol, unless the template font's own "O"
// is a circle, as in some geometric typefaces.
func TestRoundO(t *testing.T) {
	rz, err := New(&plotOpts)
	if err != nil {
		t.Fatal(err)
	}
	ring := func(x, y, r, w float64) [][]drawing.Point {
		return [][]drawing.Point{circle(x, y, r, false), circle(x, y, r-w, true)}
	}
	// "NOE" with a circle for the O
	f := rz.faces[0]
	em := 10 / f.capH
	x := 100 + f.byRune["N"].adv*em
	polys := layout(f, "N", em, 0, drawing.Point{X: 100, Y: 50}, "k")
	polys = append(polys, layout(f, "E", em, 0, drawing.Point{X: x + 11.5, Y: 50}, "k")...)
	polys = append(polys, Poly{Rings: ring(x+5.7, 55, 5, 1.2), Key: "k"})
	for i := range polys {
		polys[i].Tag = i
	}
	if got, _ := readAll(t, rz, polys); strings.ContainsAny(got, "Oo0") {
		t.Errorf("a circle read as %q", got)
	}
	// the same with a font whose "O" is that circle
	for _, f := range rz.faces {
		o := f.byRune["O"]
		o.rings = ring(0.4, f.capH/2, f.capH/2, 1.2/em)
		o.minX, o.minY, o.maxX, o.maxY = 0.4-f.capH/2, 0, 0.4+f.capH/2, f.capH
		o.holes, o.solLo, o.solHi, o.fill = 1, 0, 1, templateFill(o)
		o.round = circular(o)
	}
	if got, _ := readAll(t, rz, polys); !strings.Contains(got, "O") {
		t.Errorf("in a face with a round O: read %q", got)
	}
}
