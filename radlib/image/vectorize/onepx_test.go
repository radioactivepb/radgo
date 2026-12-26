package vectorize

import (
	"fmt"
	"image"
	"math"
	"testing"
)

// Issue #100: a stroke drawn 1 px wide traced to no shapes at all (a
// straight line) or to a few lines (an arc), with no error. The 3x3
// majority filter run before thinning erased every 1 px run: each of its
// pixels has only two ink neighbours.

// px1Line inks a 1 px line of n pixels from (x0, y0), stepping (dx, dy)
// pixels at a time, as a 1-px scan or a Bresenham plot would.
func px1Line(w, h, x0, y0, dx, dy, n int) (*image.Gray, Point, Point) {
	g := blank(w, h)
	for k := 0; k < n; k++ {
		g.Pix[(y0+k*dy)*g.Stride+x0+k*dx] = 0
	}
	a := Point{float64(x0) + 0.5, float64(y0) + 0.5}
	b := Point{float64(x0+(n-1)*dx) + 0.5, float64(y0+(n-1)*dy) + 0.5}
	return g, a, b
}

func TestTrace1pxLines(t *testing.T) {
	type dir struct {
		name   string
		dx, dy int
	}
	dirs := []dir{{"horizontal", 1, 0}, {"vertical", 0, 1}, {"45°", 1, 1}, {"135°", -1, 1}}
	for _, d := range dirs {
		for _, n := range []int{20, 60, 160} {
			name := fmt.Sprintf("%s %d px", d.name, n)
			x0 := 20
			if d.dx < 0 {
				x0 = 180
			}
			g, a, b := px1Line(200, 200, x0, 20, d.dx, d.dy, n)
			res, err := Trace(g, nil)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if math.Abs(res.StrokeWidth-1) > 0.5 {
				t.Errorf("%s: StrokeWidth %.2f", name, res.StrokeWidth)
			}
			if len(res.Shapes) != 1 || res.Shapes[0].Kind != Line {
				t.Errorf("%s: want one line, got %s", name, describe(res.Shapes))
				continue
			}
			s := res.Shapes[0]
			// The ends may stop anywhere on the end pixel (a pixel's
			// diagonal is 1.4 px), within a pixel of the drawn centres.
			e0 := math.Min(dist(s.P0, a), dist(s.P0, b))
			e1 := math.Min(dist(s.P1, a), dist(s.P1, b))
			if e0 > 1 || e1 > 1 {
				t.Errorf("%s: ends %.2f and %.2f px from the drawn ends", name, e0, e1)
			}
		}
	}
	// Slanted lines drawn as synthetic 1 px ink (pixel centres within
	// half a pixel of the line), the way the accuracy tests draw them.
	for _, deg := range []float64{0, 10, 30, 45, 60, 90, 135, 160} {
		a, b := lineEnds(deg)
		g := blank(300, 300)
		inkSeg(g, a, b, 1)
		res, err := Trace(g, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Shapes) != 1 || res.Shapes[0].Kind != Line {
			t.Errorf("synthetic %g°: want one line, got %s", deg, describe(res.Shapes))
			continue
		}
		s := res.Shapes[0]
		e0 := math.Min(dist(s.P0, a), dist(s.P0, b))
		e1 := math.Min(dist(s.P1, a), dist(s.P1, b))
		if e0 > 2.5 || e1 > 2.5 {
			t.Errorf("synthetic %g°: ends %.2f and %.2f px from the drawn ends", deg, e0, e1)
		}
	}
}

func TestTrace1pxArcs(t *testing.T) {
	for _, r := range []float64{25, 40, 60, 100} {
		for _, a0 := range []float64{0, 30, 100, 200, 290} {
			for _, sweep := range []float64{90, 200, 300} {
				c := Point{150.3, 150.55}
				st, en := a0*math.Pi/180, (a0+sweep)*math.Pi/180
				g := blank(300, 300)
				inkArc(g, c, r, st, en, 1)
				res, err := Trace(g, nil)
				if err != nil {
					t.Fatal(err)
				}
				name := fmt.Sprintf("r %g from %g° sweep %g°", r, a0, sweep)
				if len(res.Shapes) != 1 || res.Shapes[0].Kind != Arc {
					t.Errorf("%s: want one arc, got %s", name, describe(res.Shapes))
					continue
				}
				s := res.Shapes[0]
				if math.Abs(s.Radius-r) > 1 || dist(s.Center, c) > 1.5 {
					t.Errorf("%s: radius %.1f, centre %.1f px off", name, s.Radius, dist(s.Center, c))
				}
				p0 := Point{c.X + r*math.Cos(st), c.Y + r*math.Sin(st)}
				p1 := Point{c.X + r*math.Cos(en), c.Y + r*math.Sin(en)}
				e0 := math.Min(dist(s.P0, p0), dist(s.P0, p1))
				e1 := math.Min(dist(s.P1, p0), dist(s.P1, p1))
				if e0 > 2.5 || e1 > 2.5 {
					t.Errorf("%s: ends %.1f and %.1f px from the drawn ends", name, e0, e1)
				}
			}
		}
	}
}

// The drawing from issue #100: a 1 px quarter arc of radius 60 beside a
// 1 px line; and 1 px strokes that cross, which must not leave a dot or
// a zero-length line at the crossing, while a drawn junction dot stays.
func TestTrace1pxDrawing(t *testing.T) {
	g := blank(200, 200)
	inkArc(g, Point{100.3, 100.55}, 60, 0, math.Pi/2, 1)
	res, err := Trace(g, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Shapes) != 1 || res.Shapes[0].Kind != Arc {
		t.Errorf("quarter arc: want one arc, got %s", describe(res.Shapes))
	}
	inkSeg(g, Point{20.3, 20.5}, Point{180.3, 20.5}, 1)
	res, err = Trace(g, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := countKinds(res.Shapes); len(res.Shapes) != 2 || n[Line] != 1 || n[Arc] != 1 {
		t.Errorf("quarter arc and line: want one arc and one line, got %s", describe(res.Shapes))
	}

	for _, tc := range []struct {
		name  string
		draw  func(g *image.Gray)
		lines int
		arcs  int
		dots  int
	}{
		{"plus", func(g *image.Gray) {
			inkSeg(g, Point{20.3, 150.5}, Point{280.3, 150.5}, 1)
			inkSeg(g, Point{150.3, 20.5}, Point{150.3, 280.5}, 1)
		}, 2, 0, 0},
		{"tee", func(g *image.Gray) {
			inkSeg(g, Point{20.3, 150.5}, Point{280.3, 150.5}, 1)
			inkSeg(g, Point{150.3, 150.5}, Point{150.3, 280.5}, 1)
		}, 2, 0, 0},
		{"three-way crossing", func(g *image.Gray) {
			inkSeg(g, Point{50.3, 50.5}, Point{250.3, 250.5}, 1)
			inkSeg(g, Point{250.3, 50.5}, Point{50.3, 250.5}, 1)
			inkSeg(g, Point{20.3, 150.5}, Point{280.3, 150.5}, 1)
		}, 3, 0, 0},
		{"line across an arc", func(g *image.Gray) {
			inkSeg(g, Point{40.3, 80.5}, Point{260.3, 200.5}, 1)
			inkArc(g, Point{150.3, 150.55}, 60, 0.3, 2, 1)
		}, 1, 1, 0},
		{"tee with a junction dot", func(g *image.Gray) {
			inkSeg(g, Point{20.3, 150.5}, Point{280.3, 150.5}, 1)
			inkSeg(g, Point{150.3, 150.5}, Point{150.3, 280.5}, 1)
			inkDisc(g, Point{150.3, 150.5}, 3)
		}, 2, 0, 1},
	} {
		g := blank(300, 300)
		tc.draw(g)
		res, err := Trace(g, nil)
		if err != nil {
			t.Fatal(err)
		}
		n := countKinds(res.Shapes)
		if n[Line] != tc.lines || n[Arc] != tc.arcs || n[Dot] != tc.dots || len(res.Shapes) != tc.lines+tc.arcs+tc.dots {
			t.Errorf("%s: want %d lines, %d arcs and %d dots, got %s", tc.name, tc.lines, tc.arcs, tc.dots, describe(res.Shapes))
		}
		for _, s := range res.Shapes {
			if s.Kind == Line && s.Length() < 0.5 {
				t.Errorf("%s: zero-length line at (%.1f,%.1f)", tc.name, s.P0.X, s.P0.Y)
			}
		}
	}
}

func countKinds(sh []Shape) map[Kind]int {
	n := map[Kind]int{}
	for _, s := range sh {
		n[s.Kind]++
	}
	return n
}

// Strokes 1 px wide in a drawing of wider ones are traced too, dimension
// lines and hatching among walls, where they were lost with no error. Short
// hairs are still noise (noise_test.go).
func TestTrace1pxAmongWider(t *testing.T) {
	for _, sw := range []float64{3, 4, 5} {
		g := blank(400, 300)
		for x := 40.5; x < 380; x += 80 {
			inkSeg(g, Point{x, 20.5}, Point{x, 280.5}, sw)
		}
		for y := 60; y < 260; y += 20 { // from the first wide stroke to the last
			for x := 40; x < 360; x++ {
				g.Pix[y*g.Stride+x] = 0
			}
		}
		for y := 65; y < 240; y += 20 { // free, sloping
			for x := range 28 {
				g.Pix[(y+x/4)*g.Stride+48+x] = 0
			}
		}
		res, err := Trace(g, &Options{StrokeWidth: sw})
		if err != nil {
			t.Fatal(err)
		}
		level, sloping := 0.0, 0
		for _, s := range res.Shapes {
			dx, dy := math.Abs(s.P0.X-s.P1.X), math.Abs(s.P0.Y-s.P1.Y)
			switch {
			case s.Kind != Line:
				t.Errorf("stroke width %g: %v", sw, s)
			case dy < 0.5:
				level += dx
			case dx > 0.5:
				sloping++
			}
		}
		if level < 3150 || sloping != 9 {
			t.Errorf("stroke width %g: %.0f px of the ten level lines of 320, and %d of 9 sloping ones: %s", sw, level, sloping, describe(res.Shapes))
		}
	}
}

// A tint of fine lines must not cost the drawing: with each of its lines Trace
// had more shapes than it accepts, and the whole page was an error.
func TestTrace1pxTint(t *testing.T) {
	for _, every := range []int{5, 9} {
		const w, h = 1500, 1000
		g := blank(w, h)
		for y := 60; y < h-60; y++ {
			for x := 60; x < 900; x++ {
				if (x+y)%every == 0 {
					g.Pix[y*w+x] = 0
				}
			}
		}
		for x := 1000; x < 1400; x++ { // a dimension line beside it
			g.Pix[500*w+x] = 0
		}
		for i := range 12 {
			c := 50 + 80*float64(i)
			inkSeg(g, Point{40, c}, Point{960, c}, 4)
			inkSeg(g, Point{c, 40}, Point{c, 940}, 4)
		}
		res, err := Trace(g, &Options{StrokeWidth: 4, MaxShapes: 1000})
		if err != nil {
			t.Errorf("a line every %d px: %v", every, err)
			continue
		}
		long := false
		for _, s := range res.Shapes {
			long = long || s.Kind == Line && s.P0.X > 990 && s.P1.X > 990 && s.Length() > 390
		}
		if !long {
			t.Errorf("a line every %d px: the line beside the tint is not drawn", every)
		}
	}
}

// Dust bends, a drawn stroke does not.
func TestTrace1pxDust(t *testing.T) {
	const w, h = 600, 400
	g := blank(w, h)
	inkSeg(g, Point{20, 20.5}, Point{580, 20.5}, 4)
	for y := 60; y < 380; y += 20 {
		for x := 40; x < 560; x += 40 {
			for k := range 28 { // a hook, 14 px down and 14 across
				g.Pix[(y+min(k, 14))*w+x+max(k, 14)] = 0
			}
		}
	}
	res, err := Trace(g, &Options{StrokeWidth: 4})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Shapes) != 1 {
		t.Errorf("%d shapes, want the one line", len(res.Shapes))
	}
}

// Bent strokes 1 px wide that are no dust: small circles, and digits, whose
// stroke is long though it does not reach far. They were lost with no error.
func TestTrace1pxBentAmongWider(t *testing.T) {
	const w, h = 600, 400
	draw := func(x, y int, path []image.Point) *image.Gray {
		g := blank(w, h)
		inkSeg(g, Point{20, 20.5}, Point{580, 20.5}, 4)
		for i := 1; i < len(path); i++ {
			a, b := path[i-1], path[i]
			n := max(a.X-b.X, b.X-a.X, a.Y-b.Y, b.Y-a.Y)
			for k := range n + 1 {
				g.Pix[(y+a.Y+(b.Y-a.Y)*k/n)*w+x+a.X+(b.X-a.X)*k/n] = 0
			}
		}
		return g
	}
	five := []image.Point{{12, 0}, {0, 0}, {0, 9}, {8, 9}, {12, 13}, {12, 16}, {8, 20}, {0, 20}}
	var ring []image.Point
	for i := range 33 {
		s, c := math.Sincos(float64(i) * math.Pi / 16)
		p := image.Point{int(math.Round(6 * c)), int(math.Round(6 * s))}
		if len(ring) == 0 || p != ring[len(ring)-1] {
			ring = append(ring, p)
		}
	}
	for name, c := range map[string]struct {
		path  []image.Point
		least float64 // px of line and arc
	}{"digit": {five, 38}, "circle": {ring, 25}} {
		for x := 100; x < 104; x++ {
			g := draw(x, 200, c.path)
			res, err := Trace(g, &Options{StrokeWidth: 4})
			if err != nil {
				t.Fatal(err)
			}
			drawn := 0.0
			for _, s := range res.Shapes {
				if s.P0.Y > 100 || s.Center.Y > 100 {
					drawn += s.Length()
				}
			}
			if drawn < c.least {
				t.Errorf("%s at %d: %.0f px drawn, want %.0f: %s", name, x, drawn, c.least, describe(res.Shapes))
			}
		}
	}
}

// The thin strokes of a scan are 1 px wide in places and 2 px in others. The
// places of 1 px are short, and without them only crumbs are left.
func TestTrace1pxInPlaces(t *testing.T) {
	const w, h = 700, 400
	g := blank(w, h)
	inkSeg(g, Point{20, 20.5}, Point{680, 20.5}, 4)
	const n, high = 12, 40
	for i := range n {
		for k := range high { // slanted strokes, 5 rows of 2 px and 4 of 1 px
			x := 40 + 50*i + k*i/n
			g.Pix[(200+k)*w+x] = 0
			if k%9 < 5 {
				g.Pix[(200+k)*w+x+1] = 0
			}
		}
	}
	res, err := Trace(g, &Options{StrokeWidth: 4})
	if err != nil {
		t.Fatal(err)
	}
	drawn := 0.0
	for _, s := range res.Shapes {
		if s.P0.Y > 100 {
			drawn += s.Length()
		}
	}
	if want := 0.9 * n * high; drawn < want || len(res.Shapes) > n+3 {
		t.Errorf("%.0f px drawn, want %.0f: %s", drawn, want, describe(res.Shapes))
	}
}
