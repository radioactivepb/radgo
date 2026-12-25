package render

import (
	"bytes"
	"context"
	"errors"
	"math"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// counter is a target that only notes how much it is given.
type counter struct {
	paints, pieces, most int
	then                 func()
}

func (c *counter) Save()                        {}
func (c *counter) Restore()                     {}
func (c *counter) ClipRect(gfx.Rect)            {}
func (c *counter) FillRect(gfx.Rect, gfx.Paint) {}
func (c *counter) Fill(p *gfx.Path, _ gfx.Paint) {
	n := 0
	p.Walk(func(gfx.PathOp, []gfx.Point) { n++ })
	c.paints++
	c.pieces += n
	c.most = max(c.most, n)
	if c.then != nil {
		c.then()
	}
}
func (c *counter) Stroke(p *gfx.Path, _ gfx.StrokeStyle, q gfx.Paint) { c.Fill(p, q) }

// drawTo draws the 100 by 100 units at the origin on c.
func drawTo(ctx context.Context, c target, d *drawing.Drawing) error {
	o, err := options(d, &Options{Fonts: strokeOnly})
	if err != nil {
		return err
	}
	return draw(ctx, c, d, &o, View{Width: 100, Height: 100, Scale: 1, Center: pt{X: 50, Y: 50}}, nil, 1)
}

// zigzag is a spline of n points that goes through the view all the time.
func zigzag(n, degree int, lt string) *drawing.Drawing {
	e := &drawing.Spline{Style: drawing.Style{Linetype: lt}, Degree: degree}
	for i := range n {
		e.ControlPoints = append(e.ControlPoints, pt{X: float64(i%7) * 15, Y: float64(i%2) * 100})
	}
	for i := range n + degree + 1 {
		e.Knots = append(e.Knots, float64(i))
	}
	return &drawing.Drawing{Entities: []drawing.Entity{e}, Linetypes: []drawing.Linetype{{Name: "D", Pattern: []float64{2, -2}}}}
}

// TestLongLine checks that one long line is painted in parts, within the
// limit of dashes.
func TestLongLine(t *testing.T) {
	c := &counter{}
	if err := drawTo(bg, c, zigzag(50000, 3, "")); err != nil || c.pieces < 50000 || c.most > 2*batch+10 {
		t.Errorf("%v: %+v", err, c)
	}
	if testing.Short() {
		return
	}
	c = &counter{}
	d := zigzag(200000, 1, "D") // five million dashes
	if err := drawTo(bg, c, d); err != nil || c.pieces/2 > maxDashes+maxDashes/10 || c.pieces/2 < maxDashes*9/10 || c.most > 2*batch+10 {
		t.Errorf("%v: %+v", err, c)
	}
}

func TestStops(t *testing.T) {
	disk := &drawing.Hatch{Loops: [][]drawing.Vertex{{{P: pt{X: 10}, Bulge: 1}, {P: pt{X: 90}, Bulge: 1}}}}
	for _, d := range []*drawing.Drawing{zigzag(50000, 3, ""), zigzag(50000, 1, "D"), lines(disk, disk, disk)} {
		ctx, cancel := context.WithCancel(bg)
		c := &counter{then: cancel}
		if err := drawTo(ctx, c, d); !errors.Is(err, context.Canceled) || c.paints > 1 {
			t.Errorf("%v after %d paints", err, c.paints)
		}
	}
	// A text is looked at before it is set, as that takes long.
	ctx, cancel := context.WithDeadline(bg, time.Now().Add(-time.Second))
	defer cancel()
	if _, err := Image(ctx, sample(), &Options{Fonts: strokeOnly}); !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
	// A writer that fails ends the work.
	c := &counts{}
	if err := WriteSVG(bg, c, zigzag(200000, 3, ""), &Options{Width: 100}); !errors.Is(err, errFull) || c.n > 3 {
		t.Errorf("%v after %d writes", err, c.n)
	}
}

type counts struct{ n int }

func (c *counts) Write([]byte) (int, error) { c.n++; return 0, errFull }

// TestSteadyDashes moves lines that are a whole number of repeats long a
// little, which must not lay their dashes out anew.
func TestSteadyDashes(t *testing.T) {
	var f dashes
	lt := linetype{10, -10}
	for i := range 1000 {
		scale := 1 + float64(i)*0.00137
		for n := 1; n < 20; n++ {
			a := 1000.1 + float64(i)*0.013
			long := (a+float64(20*n))*scale - a*scale
			if !fitDashes(&f, lt, scale, long, 1, false) || f.repeats != float64(n) {
				t.Fatalf("%d repeats: %v", n, f.repeats)
			}
			if !fitDashes(&f, lt, scale, long-10*scale, 1, true) && n > 1 || n > 1 && f.repeats != float64(n) {
				t.Fatalf("%d repeats and a half, closed: %v", n, f.repeats)
			}
		}
	}
}

// TestTiles draws a picture in parts, which must be those of the whole.
func TestTiles(t *testing.T) {
	square := []drawing.Vertex{{P: pt{X: 10.3, Y: 10.3}, Bulge: -0.6}, {P: pt{X: 90.3, Y: 10.3}}, {P: pt{X: 90.3, Y: 90.3}, Bulge: 0.2}, {P: pt{X: 10.3, Y: 90.3}}}
	d := &drawing.Drawing{
		Linetypes:  []drawing.Linetype{{Name: "D", Pattern: []float64{3, -2}}, {Name: "DD", Pattern: []float64{10, -4, 0, -4}}},
		TextStyles: []drawing.TextStyle{{Name: "S", FontFile: "txt.shx"}},
	}
	for name, e := range map[string]drawing.Entity{
		"circle":      &drawing.Circle{Center: pt{X: 50.2, Y: 50.2}, Radius: 30},
		"thick":       &drawing.Circle{Style: drawing.Style{Lineweight: 211}, Center: pt{X: 50.2, Y: 50.2}, Radius: 30},
		"square":      &drawing.Polyline{Closed: true, Vertices: square, Style: drawing.Style{LineWidth: 3}},
		"dashed":      &drawing.Polyline{Closed: true, Vertices: square, Style: drawing.Style{LineWidth: 3, Linetype: "D"}},
		"dash-dot":    &drawing.Polyline{Closed: true, Vertices: square, Style: drawing.Style{LineWidth: 2, Linetype: "DD"}},
		"ellipse":     &drawing.Ellipse{Style: drawing.Style{Linetype: "DD"}, Center: pt{X: 50, Y: 50}, MajorAxis: pt{X: 40, Y: 10}, Ratio: 0.4, EndParam: 5},
		"open spline": &drawing.Spline{Style: drawing.Style{Linetype: "D"}, Degree: 3, ControlPoints: []pt{{X: 5, Y: 5}, {X: 5, Y: 90}, {X: 90, Y: 90}, {X: 95, Y: 5}, {X: 40, Y: 60}}, Knots: []float64{0, 0, 0, 0, 1, 2, 2, 2, 2}},
		"text":        &drawing.Text{TextStyle: "S", Value: "ABC", Height: 25, Insert: pt{X: 5, Y: 40}, Rotation: 5},
	} {
		d.Entities = []drawing.Entity{e}
		const size, n = 1000, 5
		whole := View{Width: size, Height: size, Scale: 10, Center: pt{X: 50, Y: 50}}
		a, err := Image(bg, d, &Options{View: whole, Fonts: strokeOnly})
		if err != nil {
			t.Fatal(err)
		}
		bad := 0
		for i := range n * n {
			x, y := i%n*size/n, i/n*size/n
			v := View{Width: size / n, Height: size / n, Scale: 10, Center: whole.ToDrawing(gfx.Pt(float64(x)+size/n/2, float64(y)+size/n/2))}
			b, err := Image(bg, d, &Options{View: v, Fonts: strokeOnly})
			if err != nil {
				t.Fatal(err)
			}
			for py := range b.H {
				for px := range b.W {
					if p, q := int(a.Pixel(x+px, y+py).G), int(b.Pixel(px, py).G); max(p-q, q-p) > 30 {
						bad++
					}
				}
			}
		}
		if bad > 0 {
			t.Errorf("%s: %d pixels differ", name, bad)
		}
	}
}

// TestCorners looks at the outside of the corners of wide lines.
func TestCorners(t *testing.T) {
	d := &drawing.Drawing{Linetypes: []drawing.Linetype{{Name: "DD", Pattern: []float64{10, -4, 0, -4}}}}
	for _, lt := range []string{"", "DD"} {
		d.Entities = []drawing.Entity{&drawing.Polyline{Closed: true, Style: drawing.Style{LineWidth: 8, Linetype: lt}, Vertices: []drawing.Vertex{{P: pt{X: 20, Y: 20}}, {P: pt{X: 80, Y: 20}}, {P: pt{X: 80, Y: 80}}, {P: pt{X: 20, Y: 80}}}}}
		s := at100(t, d, Options{})
		for _, p := range []pt{{X: 17, Y: 17}, {X: 82, Y: 17}, {X: 82, Y: 82}, {X: 17, Y: 82}} {
			if ink(s, p.X, p.Y) < 250 {
				t.Errorf("%q: no corner at %v", lt, p)
			}
		}
	}
	// Long lines are painted in parts, wherever that falls.
	d.Entities = nil
	for _, n := range []int{batch - 2, batch - 1, batch, batch + 1} {
		e := &drawing.Polyline{Style: drawing.Style{LineWidth: 8}}
		for i := range n {
			e.Vertices = append(e.Vertices, drawing.Vertex{P: pt{X: 20 + 30*float64(i)/float64(n), Y: 20}})
		}
		for _, p := range []pt{{X: 80, Y: 20}, {X: 80, Y: 80}, {X: 20, Y: 80}} {
			e.Vertices = append(e.Vertices, drawing.Vertex{P: p})
		}
		d.Entities = []drawing.Entity{e}
		s := at100(t, d, Options{})
		if ink(s, 82, 17) < 250 || ink(s, 82, 82) < 250 {
			t.Errorf("no corner after %d vertices", n)
		}
	}
}

// TestBoldness checks that no part of a line is drawn twice.
func TestBoldness(t *testing.T) {
	d := &drawing.Drawing{
		Linetypes: []drawing.Linetype{{Name: "D", Pattern: []float64{10, -5}}},
		Entities:  []drawing.Entity{&drawing.Polyline{Closed: true, Style: drawing.Style{Linetype: "D"}, Vertices: []drawing.Vertex{{P: pt{X: 10, Y: 50.3}}, {P: pt{X: 90, Y: 50.3}}, {P: pt{X: 90, Y: 200}}, {P: pt{X: 10, Y: 200}}}}},
	}
	s := at100(t, d, Options{})
	for x := range 80 {
		if n := thick(s, 11+x); x < 78 && n > 1.02 {
			t.Errorf("%v pixels at %d", n, 11+x)
		}
	}
}

func TestShortDashes(t *testing.T) {
	d := &drawing.Drawing{
		Linetypes: []drawing.Linetype{{Name: "D", Pattern: []float64{1, -20}}},
		Entities:  []drawing.Entity{&drawing.Line{Style: drawing.Style{Linetype: "D", Lineweight: 200}, P1: pt{Y: 50}, P2: pt{X: 105, Y: 50}}},
	}
	for _, scale := range []float64{0.99, 1.01} {
		s := at100(t, d, Options{DPI: 127, View: View{Width: 100, Height: 100, Scale: scale, Center: pt{X: 50, Y: 50}}})
		n := 0.0
		for x := range 100 {
			n += thick(s, x)
		}
		if n < 40 || n > 250 { // four dashes 1 long and 10 wide, and the ends
			t.Errorf("scale %v: %v pixels", scale, n)
		}
	}
}

// TestFarHatch is a hatch of arcs far out of the view, all around it.
func TestFarHatch(t *testing.T) {
	var l []drawing.Vertex
	for i := range 2000 {
		sin, cos := math.Sincos(float64(i) * 2 * math.Pi / 2000)
		l = append(l, drawing.Vertex{P: pt{X: 1e20 * cos, Y: 1e20 * sin}, Bulge: 1})
	}
	d := lines(&drawing.Hatch{Loops: [][]drawing.Vertex{l}})
	o, _ := options(d, nil)
	p := newPlotter(bg, d, &o)
	p.scale, p.up, p.dev, p.minWidth = 1, -1, 1, 1
	p.view = rect{max: pt{X: 100, Y: 100}}
	c := &counter{}
	p.pen.c = c
	if err := p.all(); err != nil || cap(p.pts) > 4000 || c.pieces == 0 {
		t.Errorf("%v: %d points kept, %d drawn", err, cap(p.pts), c.pieces)
	}
}

// TestCutFar: an outline around r is cut to r itself, however far away its
// corners are and however the processor rounds.
func TestCutFar(t *testing.T) {
	r := rect{pt{X: -7, Y: -7}, pt{X: 107, Y: 107}}
	for _, size := range []float64{1e3, 1e12, 1e16, 1e20, 1e40} {
		for turn := range 360 {
			var in, spare []pt
			for i := range 5 {
				sin, cos := math.Sincos(float64(turn)*math.Pi/180 + float64(i)*2*math.Pi/5)
				in = append(in, pt{X: size * cos, Y: size * sin})
			}
			box := none
			area := 0.0
			out := cut(in, &spare, r)
			for i, q := range out {
				box.add(q)
				area += q.Cross(out[(i+1)%len(out)]) / 2
			}
			if box != r || math.Abs(area-114*114) > 1e-6 {
				t.Fatalf("size %g, turned by %d: %v, area %v", size, turn, out, area)
			}
		}
	}
}

func liberation(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../font/outlinetext/fonts/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestNewFonts(t *testing.T) {
	f, err := NewFonts(liberation(t, "LiberationSans-Regular.ttf"), liberation(t, "LiberationSans-Bold.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewFonts([]byte("no font")); err == nil {
		t.Error("no error for a file that isn't a font")
	}
	d := &drawing.Drawing{TextStyles: []drawing.TextStyle{
		{Name: "R", FontFile: "whatever.ttf"}, {Name: "B", FontFile: "x.ttf", Family: "Liberation Sans", Bold: true}, {Name: "S", FontFile: "txt"},
	}}
	draw := func(ts, s string) *gfx.Surface {
		d.Entities = []drawing.Entity{&drawing.Text{TextStyle: ts, Value: s, Height: 40, Insert: pt{X: 10, Y: 30}}}
		return at100(t, d, Options{Fonts: f})
	}
	area := func(s *gfx.Surface) (n float64) {
		for x := range s.W {
			n += thick(s, x)
		}
		return n
	}
	// Capitals are as high as the text; an H of Arial is 1.0 wide with 0.72
	// of an advance to 0.716 of height.
	if x0, y0, x1, y1 := inkBox(draw("R", "H")); y0 != 30 || y1 < 69 || y1 > 71 || x0 < 13 || x0 > 16 || x1 < 45 || x1 > 48 {
		t.Errorf("H in %d,%d to %d,%d", x0, y0, x1, y1)
	}
	r, b, s := area(draw("R", "H")), area(draw("B", "H")), area(draw("S", "H"))
	if !(b > r*1.3 && r > s*2) {
		t.Errorf("regular %v, bold %v, strokes %v", r, b, s)
	}
	// The stroke font lacks this one.
	if n := area(draw("S", "é")); n < 200 {
		t.Errorf("é: %v", n)
	}
	// A mark stays on its letter, also where a font has no letter with it.
	x := f.width(t, "x", "R")
	if w := f.width(t, "x\u0302", "R"); math.Abs(w-x) > 1e-9 {
		t.Errorf("x is %v wide, and %v with a mark", x, w)
	}
	// Hebrew runs from the right.
	l, _ := f.layout("אi", &drawing.TextStyle{FontFile: "a.ttf"}, nil, func() bool { return false })
	if len(l) != 2 || l[0].x >= l[1].x || l[0].g.advance > l[1].g.advance {
		t.Errorf("%d letters, the first of advance %v", len(l), l[0].g.advance)
	}
}

func (f *Fonts) width(t *testing.T, s, _ string) float64 {
	t.Helper()
	_, w := f.layout(s, &drawing.TextStyle{FontFile: "a.ttf"}, nil, func() bool { return false })
	return w
}

// TestWinding checks that letters fill the same way round, so that they don't
// cut holes in each other, whatever way their font has them.
func TestWinding(t *testing.T) {
	sf, err := sfnt.Parse(liberation(t, "LiberationSans-Regular.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	f := newFace(sf)
	turn := func(g *glyph) (sum float64) {
		for _, l := range g.lines {
			for i, s := range l {
				sum += s.a.Cross(s.d)
				if next := l[(i+1)%len(l)]; next.a != s.d {
					t.Fatal("a gap in an outline")
				}
			}
		}
		return sum
	}
	g := f.glyph(sf.GlyphIndex('l'))
	if turn(g) >= 0 {
		t.Fatal("not clockwise")
	}
	turned := &glyph{lines: [][]seg{append([]seg(nil), g.lines[0]...)}}
	turned.reverse()
	if turn(turned) <= 0 {
		t.Error("not turned round")
	}
}

func TestSharedSystemFonts(t *testing.T) {
	d := &drawing.Drawing{TextStyles: []drawing.TextStyle{{Name: "T", FontFile: "times.ttf"}}}
	for i, s := range []string{"Pump 3 Ø20", "насос", "泵", "مضخة", "x\u0302"} {
		d.Entities = append(d.Entities, &drawing.Text{Value: s, Height: 5, Insert: pt{Y: float64(10 * i)}}, &drawing.Text{TextStyle: "T", Value: s, Height: 5, Insert: pt{X: 50, Y: float64(10 * i)}})
	}
	var pics [4]bytes.Buffer
	var wg sync.WaitGroup
	for i := range pics {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := WriteSVG(bg, &pics[i], d, &Options{Width: 100}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	for i := range pics {
		if !bytes.Equal(pics[i].Bytes(), pics[0].Bytes()) {
			t.Error("pictures differ")
		}
	}
}

func TestReadersValues(t *testing.T) {
	red := drawing.Color{R: 255}
	d := &drawing.Drawing{
		Layers:     []drawing.Layer{{Name: "L", ACI: drawing.ACIByBlock, Color: red}},
		TextStyles: []drawing.TextStyle{{Name: "S", FontFile: "txt.shx"}},
	}
	box := [][]drawing.Vertex{{{P: pt{}}, {P: pt{X: 100}}, {P: pt{X: 100, Y: 100}}, {P: pt{Y: 100}}}}
	d.Entities = []drawing.Entity{&drawing.Hatch{Style: drawing.Style{Layer: "L", ACI: drawing.ACIByLayer}, Loops: box}}
	if c := at100(t, d, Options{}).Pixel(50, 50); c != gfx.RGB(255, 0, 0) {
		t.Errorf("a layer of no index: %v", c)
	}
	d.Entities = []drawing.Entity{&drawing.Hatch{Style: drawing.Style{ACI: 300, TrueColor: true}, Loops: box}}
	if c := at100(t, d, Options{Background: gfx.RGB(1, 1, 1)}).Pixel(50, 50); c != gfx.RGB(255, 255, 255) {
		t.Errorf("black on black: %v", c)
	}
	d.Entities = nil
	if c := at100(t, d, Options{Background: gfx.RGBA(255, 0, 0, 128)}).Pixel(50, 50); c.A != 128 {
		t.Errorf("a thin background: %v", c)
	}
	// Text of an unknown alignment starts at Insert, and aligned text needs
	// no height.
	for _, e := range []drawing.Text{
		{Insert: pt{X: 10, Y: 30}, Height: 24, HAlign: 9, VAlign: -4},
		{Insert: pt{X: 10, Y: 30}, Align: pt{X: 58, Y: 30}, HAlign: alignAligned},
	} {
		e.TextStyle, e.Value = "S", "HH"
		d.Entities = []drawing.Entity{&e}
		if x0, y0, x1, y1 := inkBox(at100(t, d, Options{})); max(x0-10, 10-x0) > 1 || max(y0-30, 30-y0) > 1 || max(x1-50, 50-x1) > 1 || max(y1-54, 54-y1) > 1 {
			t.Errorf("%+v: %d,%d to %d,%d", e, x0, y0, x1, y1)
		}
	}
	// A polyline in one place, and the edge of a very wide one.
	d.Entities = []drawing.Entity{&drawing.Polyline{Style: drawing.Style{LineWidth: 6}, Vertices: []drawing.Vertex{{P: pt{X: 50, Y: 50}}, {P: pt{X: 50, Y: 50}}}}}
	if s := at100(t, d, Options{}); ink(s, 52, 52) < 250 || ink(s, 56, 50) > 5 {
		t.Error("no dot for a polyline in one place")
	}
	d.Entities = []drawing.Entity{&drawing.Polyline{Style: drawing.Style{LineWidth: 100}, Vertices: []drawing.Vertex{{}, {P: pt{X: 100}}}}}
	if s := at100(t, d, Options{View: View{Width: 100, Height: 100, Scale: 1e6, Center: pt{X: 50, Y: 50}}}); ink(s, 50, 45) < 250 || ink(s, 50, 55) > 5 {
		t.Error("the edge of a wide line is not where it should be")
	}
	if s, err := Image(bg, d, &Options{View: View{Width: 1e-9, Height: 1e-9, Scale: 1}}); err != nil || s.W != 1 || s.H != 1 {
		t.Errorf("a tiny picture: %v", err)
	}
}

// TestDashLimitInLine: the limit on dashes holds inside one line too, and what
// is left of the line is solid.
func TestDashLimitInLine(t *testing.T) {
	d := &drawing.Drawing{
		Linetypes: []drawing.Linetype{{Name: "D", Pattern: []float64{3, -2}}},
		Entities: []drawing.Entity{&drawing.Polyline{
			Style:    drawing.Style{Linetype: "D", LineWidth: 1e30},
			Vertices: []drawing.Vertex{{P: pt{Y: 50}}, {P: pt{X: 1e6, Y: 50}}},
		}},
	}
	o, err := options(d, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := newPlotter(bg, d, &o)
	p.pen.c = &counter{}
	p.scale, p.up, p.dev, p.minWidth, p.mm = 1, -1, 1, 1, 1
	p.view = rect{max: drawing.Point{X: 100, Y: 100}}
	p.dashed = maxDashes - 1000
	if err := p.all(); err != nil {
		t.Fatal(err)
	}
	if p.dashed != maxDashes {
		t.Errorf("%d dashes, want %d", p.dashed, maxDashes)
	}
	// Where the dashes stop, the line goes on to its end.
	d.Entities[0] = &drawing.Line{Style: drawing.Style{Linetype: "D"}, P1: pt{Y: 50}, P2: pt{X: 100, Y: 50}}
	pic := gfx.NewSurface(100, 100)
	pic.Clear(gfx.RGB(255, 255, 255))
	p.pen, p.scale = pen{c: pic, end: p.check}, 1
	p.origin = drawing.Point{Y: 100}
	p.dashed = maxDashes - 4
	if err := p.all(); err != nil {
		t.Fatal(err)
	}
	gaps := 0
	for x := range 100 {
		if ink(pic, float64(x), 50)+ink(pic, float64(x), 49) < 100 {
			if gaps++; x > 25 {
				t.Errorf("a gap at %d", x)
			}
		}
	}
	if gaps == 0 {
		t.Error("no dashes")
	}
}

// TestLongTexts: a text of characters that no font has, or of marks without
// end, doesn't keep the fonts to itself, and stops with its context.
func TestLongTexts(t *testing.T) {
	var none []rune
	for i := range rune(maxRunes) {
		none = append(none, 0x40000+i)
	}
	SystemFonts().layout("A\u05d0", &drawing.TextStyle{}, nil, func() bool { return false })
	for name, s := range map[string]string{"unassigned": string(none), "marks": "\u0628" + strings.Repeat("\u064e", 16000)} {
		asked := 0
		l, _ := SystemFonts().layout(s, &drawing.TextStyle{FontFile: "arial.ttf"}, nil, func() bool {
			// Another drawing's text gets its turn.
			SystemFonts().layout("A", &drawing.TextStyle{FontFile: "arial.ttf"}, nil, func() bool { return false })
			asked++
			return asked == 3
		})
		if asked != 3 || len(l) >= maxRunes {
			t.Errorf("%s: asked %d times, %d letters", name, asked, len(l))
		}
		ctx, cancel := context.WithTimeout(bg, 10*time.Millisecond)
		start := time.Now()
		_, err := Image(ctx, &drawing.Drawing{Entities: []drawing.Entity{&drawing.Text{Value: s, Height: 1}}}, nil)
		cancel()
		if took := time.Since(start); took > 2*time.Second || err != nil && !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: %v after %v", name, err, took)
		}
	}
}

// TestPiledMarks: marks without end on one letter are shaped in pieces, as
// the time grows with the square of their number.
func TestPiledMarks(t *testing.T) {
	turns := 0
	(&Fonts{}).layout("x"+strings.Repeat("\u0301", 16000), &drawing.TextStyle{}, nil, func() bool { turns++; return false })
	if once := 16001 / turnRunes; turns < once+16001/(4*turnRunes) {
		t.Errorf("%d turns: all in one piece", turns)
	}
}

// TestMirroredStrokes: brackets in right-to-left text open the right way in
// the stroke font too.
func TestMirroredStrokes(t *testing.T) {
	f := &Fonts{}
	l, _ := f.layout("(\u05d0[<\u05d1", &drawing.TextStyle{FontFile: "txt.shx"}, nil, func() bool { return false })
	var want []*glyph
	for _, r := range []rune{utf8.RuneError, '>', ']', utf8.RuneError, ')'} {
		want = append(want, f.stroke[r])
	}
	if len(l) != len(want) {
		t.Fatalf("%d letters", len(l))
	}
	for i := range l {
		if l[i].g != want[i] {
			t.Errorf("letter %d is the wrong one", i)
		}
	}
}

// TestLongNames: the names of linetypes and text styles that entities share
// are looked up without regard to case, and long ones made ready once.
func TestLongNames(t *testing.T) {
	long := strings.Repeat("ab", 100)
	d := &drawing.Drawing{
		Linetypes:  []drawing.Linetype{{Name: strings.ToUpper(long), Pattern: []float64{1, -1}}},
		TextStyles: []drawing.TextStyle{{Name: long, FontFile: "x.shx"}},
	}
	o, err := options(d, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := newStyles(d, &o)
	st := &drawing.Style{Linetype: long}
	for range 2 {
		if k, ok := s.look(st); !ok || len(k.lt) != 2 {
			t.Errorf("linetype %v", k.lt)
		}
		if ts := s.textStyle(long); ts.FontFile != "x.shx" {
			t.Errorf("text style %+v", ts)
		}
	}
	if n := testing.AllocsPerRun(10, func() { s.look(st); s.textStyle(long) }); n != 0 || len(s.keys) != 1 {
		t.Errorf("%v allocations, %d keys", n, len(s.keys))
	}
}

func TestTooLargeSides(t *testing.T) {
	for _, x := range []float64{1e5, 1e9, 1e30} {
		d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Line{P2: pt{X: x, Y: x}}}}
		if _, err := Image(bg, d, &Options{Scale: 1}); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%v: %v", x, err)
		}
	}
	if _, err := Image(bg, &drawing.Drawing{}, &Options{Width: math.Inf(1)}); !errors.Is(err, ErrOption) {
		t.Errorf("an infinite width: %v", err)
	}
}

// TestUnlistedTextStyle: a text style that the drawing doesn't list, or none,
// is its Standard style, or Arial where it has no such one.
func TestUnlistedTextStyle(t *testing.T) {
	d := &drawing.Drawing{TextStyles: []drawing.TextStyle{{Name: "", FontFile: "no.shx"}, {Name: "standard", FontFile: "txt.shx"}, {Name: "S", FontFile: "s.shx"}}}
	for _, c := range [][2]string{{"", "txt.shx"}, {"missing", "txt.shx"}, {"STANDARD", "txt.shx"}, {"s", "s.shx"}} {
		if ts := newStyles(d, &Options{}).textStyle(c[0]); ts.FontFile != c[1] {
			t.Errorf("style %q has the font %s, want %s", c[0], ts.FontFile, c[1])
		}
	}
	if ts := newStyles(&drawing.Drawing{}, &Options{}).textStyle("missing"); ts.FontFile != "arial.ttf" {
		t.Errorf("without a Standard style: %s", ts.FontFile)
	}
}
