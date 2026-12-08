package outlinetext

import (
	"errors"
	"math"
	"math/rand"
	"testing"

	"git.radon.win/radon/radlib-go/cad/drawing"
)

// outline lays out s with the bundled font and returns each glyph's rings as
// separate polygons, rotated by angle a, like a plotter driver would draw them.
func outline(t *testing.T, s string, em, a float64, at drawing.Point) []Poly {
	rz, err := New(&Options{NoSystemFonts: true})
	if err != nil {
		t.Fatal(err)
	}
	f := rz.faces[0]
	byRune := map[string]*template{}
	for _, g := range f.glyphs {
		byRune[g.r] = g
	}
	var polys []Poly
	x := 0.0
	for _, r := range s {
		g := byRune[string(r)]
		if g == nil {
			x += f.spaceAdv * em
			continue
		}
		var rings [][]drawing.Point
		for _, rg := range g.rings {
			q := make([]drawing.Point, len(rg))
			for i, p := range rg {
				v := drawing.Point{X: x + p.X*em, Y: p.Y * em}
				q[i] = unrotPt(v, a).Add(at)
			}
			rings = append(rings, q)
		}
		polys = append(polys, Poly{Rings: rings, Key: "k", Tag: len(polys)})
		x += g.adv * em
	}
	return polys
}

func TestRecognizeOutlines(t *testing.T) {
	cases := []struct {
		s string
		a float64
	}{
		{"TB6-L1 F1-2", 0},
		{"THERMOSTAT SET TO 80°F", 0},
		{"SOV12", math.Pi / 2},
		{"1.2KΩ 20W", 0},
	}
	for _, c := range cases {
		polys := outline(t, c.s, 5, c.a, drawing.Point{X: 100, Y: 50})
		rz, err := New(&Options{MaxCapH: 40, MinCapH: 1, TouchEps: 0.03, NoSystemFonts: true})
		if err != nil {
			t.Fatal(err)
		}
		runs, err := rz.Recognize(polys)
		if err != nil {
			t.Fatal(err)
		}
		if len(runs) != 1 || runs[0].Text() != c.s || math.Abs(runs[0].Angle-c.a) > 1e-9 {
			var got []string
			for _, r := range runs {
				got = append(got, r.Text())
			}
			t.Errorf("%q: got %q", c.s, got)
			continue
		}
		if o := runs[0].Glyphs[0].Origin; o.Dist(drawing.Point{X: 100, Y: 50}) > 0.05 {
			t.Errorf("%q: origin %v", c.s, o)
		}
		if math.Abs(runs[0].Size-5) > 0.05 {
			t.Errorf("%q: size %v", c.s, runs[0].Size)
		}
	}
}

func TestLimits(t *testing.T) {
	rz, err := New(&Options{NoSystemFonts: true, MaxPolys: 2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rz.Recognize(make([]Poly, 3)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxPolys: %v", err)
	}
	if _, err := New(&Options{Regular: []byte("not a font")}); err == nil {
		t.Error("bad font accepted")
	}
}

func TestLongStripAndGlyphs(t *testing.T) {
	// A long thin polygon (a plotted line) beside text must not be read as
	// text, nor blow up rasterisation.
	polys := outline(t, "K1", 5, 0, drawing.Point{X: 0, Y: 0})
	polys = append(polys, Poly{Rings: [][]drawing.Point{{{X: -1000, Y: -2}, {X: 1000, Y: -2}, {X: 1000, Y: -1.9}, {X: -1000, Y: -1.9}}}, Key: "k", Tag: 99, Strip: true})
	rz, _ := New(&Options{NoSystemFonts: true, MaxCapH: 40, MinCapH: 1})
	runs, err := rz.Recognize(polys)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].Text() != "K1" {
		t.Errorf("got %d runs", len(runs))
	}
}

func FuzzRecognize(f *testing.F) {
	f.Add(int64(1), uint8(10))
	rz, err := New(&Options{NoSystemFonts: true, MaxCapH: 40, MinCapH: 0.5})
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, seed int64, n uint8) {
		rnd := rand.New(rand.NewSource(seed))
		var polys []Poly
		for i := 0; i < int(n%40); i++ {
			var ring []drawing.Point
			for k := 0; k < 3+rnd.Intn(8); k++ {
				ring = append(ring, drawing.Point{X: rnd.Float64() * 50, Y: rnd.Float64() * 20})
			}
			polys = append(polys, Poly{Rings: [][]drawing.Point{ring}, Key: "k", Tag: i, Strip: rnd.Intn(4) == 0})
		}
		rz.Recognize(polys)
	})
}
