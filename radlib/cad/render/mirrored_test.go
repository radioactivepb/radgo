package render

import (
	"fmt"
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/internal/expand"
)

// mirrored gives every alignment of a text in every mirroring.
func mirrored(f func(name string, e drawing.Text)) {
	for h := drawing.AlignLeft; h <= drawing.AlignFit; h++ {
		for v := drawing.VAlignBaseline; v <= drawing.VAlignTop; v++ {
			for gen := range 4 {
				e := drawing.Text{Insert: pt{X: 10, Y: 20}, Align: pt{X: 50, Y: 20}, Height: 4, WidthScale: 1.5, Oblique: 20, Value: "AB",
					HAlign: h, VAlign: v, Backwards: gen&1 != 0, UpsideDown: gen&2 != 0}
				f(fmt.Sprintf("alignment %d/%d, mirroring %d", h, v, gen), e)
			}
		}
	}
}

func near(a, b pt) bool { return a.Dist(b) < 1e-9*(1+a.Len()) }

// A mirrored text is the mirror image of the plain one, in the point that
// places it, or in the middle between its two points.
func TestMirroredText(t *testing.T) {
	mirrored(func(name string, e drawing.Text) {
		plain := e
		plain.Backwards, plain.UpsideDown = false, false
		a, ok := placeText(&plain, 7)
		b, ok2 := placeText(&e, 7)
		if !ok || !ok2 {
			t.Fatal(name)
		}
		c := e.Align
		switch {
		case e.HAlign == alignAligned || e.HAlign == drawing.AlignFit:
			c = e.Insert.Lerp(e.Align, 0.5)
		case e.HAlign == 0 && e.VAlign == 0:
			c = e.Insert
		}
		x, y := 1.0, 1.0
		if e.Backwards {
			x = -1
		}
		if e.UpsideDown {
			y = -1
		}
		m := expand.Matrix{A: x, D: y, E: c.X - x*c.X, F: c.Y - y*c.Y}
		vec := func(p pt) pt { return pt{X: x * p.X, Y: y * p.Y} }
		if !near(m.Apply(a.start), b.start) || !near(vec(a.along), b.along) || !near(vec(a.up), b.up) {
			t.Errorf("%s: %+v, of the plain one %+v", name, b, a)
		}
	})
	// And in a picture.
	e := drawing.Text{Insert: pt{X: 50, Y: 50}, Height: 20, Value: "L"}
	a := at100(t, lines(&e), Options{})
	f := e
	f.Backwards = true
	b := at100(t, lines(&f), Options{})
	x0, y0, x1, y1 := inkBox(a)
	if u0, v0, u1, v1 := inkBox(b); u0 != 100-x1 || u1 != 100-x0 || v0 != y0 || v1 != y1 {
		t.Errorf("backwards in %d,%d to %d,%d, plain in %d,%d to %d,%d", u0, v0, u1, v1, x0, y0, x1, y1)
	}
}

// An insert that isn't mirrored turns, scales and slants a mirrored text as it
// does any other thing. In a mirrored one it stays as it reads, over the
// same box.
func TestTransformMirroredText(t *testing.T) {
	for _, m := range []expand.Matrix{
		{A: 2, D: 2, E: 5},
		{A: math.Cos(1), B: math.Sin(1), C: -math.Sin(1), D: math.Cos(1), F: 3},
		{A: 3, D: 1},
		{A: 2, B: 0.5, C: -0.3, D: 1},
		{A: -1, D: 1, E: 9},
		{A: 2, D: -1},
	} {
		mirrored(func(name string, e drawing.Text) {
			if e.HAlign == alignAligned || e.HAlign == drawing.AlignFit {
				return // the font gives their size
			}
			g, ok := expand.Transform(&e, m).(*drawing.Text)
			if !ok || g.Backwards != e.Backwards || g.UpsideDown != e.UpsideDown {
				t.Fatalf("%s: %+v", name, g)
			}
			a, _ := placeText(&e, 7)
			b, _ := placeText(g, 7)
			at := func(p place, x, y float64) pt { return p.start.Add(p.along.Scale(x)).Add(p.up.Scale(y)) }
			// The corners of its box; in a mirrored one the letters begin at the
			// other end, and lean the other way.
			for _, c := range [][2]float64{{0, 0}, {7, 0}, {0, 1}, {7, 1}} {
				want := m.Apply(at(a, c[0], c[1]))
				if m.A*m.D-m.B*m.C < 0 {
					if e.VAlign != 0 || c[1] != 0 {
						continue
					}
					c[0] = 7 - c[0]
				}
				if got := at(b, c[0], c[1]); !near(want, got) && e.VAlign == 0 && e.HAlign != alignMiddle {
					t.Errorf("%v, %s: corner %v is at %v, want %v", m, name, c, got, want)
				}
			}
		})
	}
}
