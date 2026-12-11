package vectorize

import (
	"fmt"
	"image"
	"math"
	"math/rand/v2"
	"testing"
)

// Review of #100: keeping every pixel that bridges two runs of ink in
// smooth let 1 px noise survive on wide strokes. A hair 2 or more
// pixels long kept all but its tip, thinning made it a spur, and the
// spur's junction cut the stroke into pieces; salt touching a stroke
// came out as short lines. The plain majority filter (before #100)
// removed both, and so must the filter that keeps 1 px strokes.

// inkHair inks a 1 px hair of n pixels going out from p in direction
// (ux, uy), starting on the first pixel beyond p.
func inkHair(g *image.Gray, p Point, ux, uy float64, n int) {
	b := g.Bounds()
	last := image.Point{-1, -1}
	for k, d := 0, 0.5; k < n; d += 0.25 {
		q := image.Point{int(math.Floor(p.X + d*ux)), int(math.Floor(p.Y + d*uy))}
		if q == last {
			continue
		}
		last = q
		k++
		if q.In(b) {
			g.Pix[(q.Y-b.Min.Y)*g.Stride+q.X-b.Min.X] = 0
		}
	}
}

func TestTraceHairsOnArcs(t *testing.T) {
	for _, w := range []float64{2, 3, 4, 5, 6} {
		for _, r := range []float64{40, 60, 80} {
			for _, hair := range []int{1, 2, 3} {
				if hair > int(w) {
					// A hair longer than the stroke is wide is a stroke
					// of its own (the plain filter kept some too).
					continue
				}
				for _, step := range []float64{0.35, 200.0 / 7 * math.Pi / 180} {
					c := Point{150.3, 150.55}
					a0 := 0.2
					a1 := a0 + 200*math.Pi/180
					g := blank(300, 300)
					inkArc(g, c, r, a0, a1, w)
					for a := a0 + step/2; a < a1-0.1; a += step {
						ux, uy := math.Cos(a), math.Sin(a)
						inkHair(g, Point{c.X + (r+w/2)*ux, c.Y + (r+w/2)*uy}, ux, uy, hair)
					}
					res, err := Trace(g, nil)
					if err != nil {
						t.Fatal(err)
					}
					name := fmt.Sprintf("w %g r %g hairs %d px every %.2f rad", w, r, hair, step)
					if len(res.Shapes) != 1 || res.Shapes[0].Kind != Arc {
						t.Errorf("%s: want one arc, got %s", name, describe(res.Shapes))
						continue
					}
					if s := res.Shapes[0]; math.Abs(s.Radius-r) > w/2 || dist(s.Center, c) > w {
						t.Errorf("%s: radius %.1f, centre %.1f px off", name, s.Radius, dist(s.Center, c))
					}
				}
			}
		}
	}
}

func TestTraceHairsOnLines(t *testing.T) {
	for _, w := range []float64{2, 3, 4, 5, 6} {
		for _, deg := range []float64{0, 30, 45, 70, 90} {
			for _, hair := range []int{2, 3} {
				a, b := lineEnds(deg)
				g := blank(300, 300)
				inkSeg(g, a, b, w)
				l := dist(a, b)
				ux, uy := (b.X-a.X)/l, (b.Y-a.Y)/l
				for k := 1; k <= 6; k++ {
					t0 := l * float64(k) / 7
					side := float64(1 - 2*(k%2))
					nx, ny := -uy*side, ux*side
					p := Point{a.X + t0*ux + w/2*nx, a.Y + t0*uy + w/2*ny}
					inkHair(g, p, nx, ny, hair)
				}
				res, err := Trace(g, nil)
				if err != nil {
					t.Fatal(err)
				}
				if len(res.Shapes) != 1 || res.Shapes[0].Kind != Line {
					t.Errorf("w %g %g° hairs %d px: want one line, got %s", w, deg, hair, describe(res.Shapes))
				}
			}
		}
	}
}

// inkSalt scatters n single pixels, n/2 diagonal triplets and n/2
// four-pixel doglegs over g, some of them on or beside the ink.
func inkSalt(g *image.Gray, rng *rand.Rand, n int) {
	b := g.Bounds()
	set := func(x, y int) {
		if (image.Point{x, y}).In(b) {
			g.Pix[(y-b.Min.Y)*g.Stride+x-b.Min.X] = 0
		}
	}
	for range n {
		set(rng.IntN(b.Dx()), rng.IntN(b.Dy()))
	}
	for range n / 2 {
		x, y, s := rng.IntN(b.Dx()), rng.IntN(b.Dy()), 1-2*rng.IntN(2)
		set(x, y)
		set(x+1, y+s)
		set(x+2, y+2*s)
	}
	for range n / 2 {
		x, y := rng.IntN(b.Dx()), rng.IntN(b.Dy())
		set(x, y)
		set(x+1, y)
		set(x+1, y+1)
		set(x+2, y+1)
	}
}

// Light salt beside wide strokes gives the same shapes as the clean
// drawing: no extra short lines where salt touches a stroke.
func TestTraceLightSalt(t *testing.T) {
	for _, w := range []float64{2, 3, 4, 5, 6} {
		for _, deg := range []float64{30, 45} {
			draw := func() *image.Gray {
				g := blank(300, 300)
				a, b := lineEnds(deg)
				inkSeg(g, a, b, w)
				inkArc(g, Point{150.3, 150.55}, 70, 0.5, 2.5, w)
				return g
			}
			clean, err := Trace(draw(), nil)
			if err != nil {
				t.Fatal(err)
			}
			want := countKinds(clean.Shapes)
			for seed := range uint64(4) {
				g := draw()
				inkSalt(g, rand.New(rand.NewPCG(seed, 100)), 30)
				res, err := Trace(g, nil)
				if err != nil {
					t.Fatal(err)
				}
				got := countKinds(res.Shapes)
				if got[Line] != want[Line] || got[Arc] != want[Arc] || len(res.Shapes) != len(clean.Shapes) {
					t.Errorf("w %g %g° seed %d: clean drawing gives %s; with salt %s", w, deg, seed, describe(clean.Shapes), describe(res.Shapes))
				}
			}
		}
	}
}
