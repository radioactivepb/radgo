package render

import (
	"bytes"
	"context"
	"errors"
	"math"
	"strings"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/image/svg"
)

type pt = drawing.Point

var bg = context.Background()

// strokeOnly has no fonts but the package's own.
var strokeOnly = &Fonts{}

func lines(es ...drawing.Entity) *drawing.Drawing { return &drawing.Drawing{Entities: es} }

// at100 draws d with (0, 0) to (100, 100) in 100 by 100 pixels.
func at100(t *testing.T, d *drawing.Drawing, o Options) *gfx.Surface {
	t.Helper()
	if o.View.Scale == 0 && o.Sheet == 0 {
		o.View = View{Width: 100, Height: 100, Scale: 1, Center: pt{X: 50, Y: 50}}
	}
	if o.Fonts == nil {
		o.Fonts = strokeOnly
	}
	s, err := Image(bg, d, &o)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// ink returns how dark the pixel is that holds the point (x, y), y up, in a
// picture of at100.
func ink(s *gfx.Surface, x, y float64) int {
	c := s.Pixel(int(math.Floor(x)), 99-int(math.Floor(y)))
	return 255 - (int(c.R)+int(c.G)+int(c.B))/3
}

// inkBox returns the bounds of all that is darker than half, y up.
func inkBox(s *gfx.Surface) (x0, y0, x1, y1 int) {
	x0, y0 = s.W, s.H
	for y := range s.H {
		for x := range s.W {
			if c := s.Pixel(x, y); (int(c.R)+int(c.G)+int(c.B))/3 < 128 {
				x0, x1 = min(x0, x), max(x1, x+1)
				y0, y1 = min(y0, s.H-1-y), max(y1, s.H-y)
			}
		}
	}
	return
}

func TestEntities(t *testing.T) {
	mid := math.Sqrt(0.5)
	for _, c := range []struct {
		name    string
		e       drawing.Entity
		on, off []pt
	}{
		{"line", &drawing.Line{P1: pt{X: 10, Y: 20.5}, P2: pt{X: 90, Y: 20.5}}, []pt{{X: 11, Y: 20}, {X: 89, Y: 20}}, []pt{{X: 8, Y: 20}, {X: 50, Y: 23}, {X: 92, Y: 20}}},
		{"point", &drawing.Line{P1: pt{X: 50.5, Y: 50.5}, P2: pt{X: 50.5, Y: 50.5}}, []pt{{X: 50, Y: 50}}, []pt{{X: 53, Y: 50}}},
		{"circle", &drawing.Circle{Center: pt{X: 50, Y: 50}, Radius: 30}, []pt{{X: 80, Y: 50}, {X: 50, Y: 80}, {X: 50 - 30*mid, Y: 50 - 30*mid}}, []pt{{X: 50, Y: 50}, {X: 76, Y: 76}}},
		{"arc", &drawing.Arc{Center: pt{X: 50, Y: 50}, Radius: 30, StartAngle: 270, EndAngle: 90}, []pt{{X: 80, Y: 50}, {X: 50 + 30*mid, Y: 50 + 30*mid}}, []pt{{X: 20, Y: 50}, {X: 50 - 30*mid, Y: 50 + 30*mid}}},
		{"ellipse arc", &drawing.Ellipse{Center: pt{X: 50, Y: 50}, MajorAxis: pt{Y: 40}, Ratio: 0.5, StartParam: 0, EndParam: math.Pi}, []pt{{X: 30, Y: 50}, {X: 50 - 20*mid, Y: 50 + 40*mid}}, []pt{{X: 70, Y: 50}}},
		{"bulge up", &drawing.Polyline{Vertices: []drawing.Vertex{{P: pt{X: 80, Y: 50}, Bulge: 1}, {P: pt{X: 20, Y: 50}}}}, []pt{{X: 50, Y: 80}}, []pt{{X: 50, Y: 20}, {X: 50, Y: 50}}},
		{"bulge down", &drawing.Polyline{Vertices: []drawing.Vertex{{P: pt{X: 80, Y: 50}, Bulge: -1}, {P: pt{X: 20, Y: 50}}}}, []pt{{X: 50, Y: 20}}, []pt{{X: 50, Y: 80}}},
		{"small bulge", &drawing.Polyline{Vertices: []drawing.Vertex{{P: pt{X: 80, Y: 50}, Bulge: math.Tan(math.Pi / 8)}, {P: pt{X: 20, Y: 50}}}}, []pt{{X: 50, Y: 50 + 30*math.Tan(math.Pi/8)}}, []pt{{X: 50, Y: 50}}},
		{"large bulge", &drawing.Polyline{Vertices: []drawing.Vertex{{P: pt{X: 55, Y: 30}, Bulge: 5}, {P: pt{X: 45, Y: 30}}}}, []pt{{X: 50, Y: 55}}, []pt{{X: 50, Y: 30}}},
		{"closed", &drawing.Polyline{Closed: true, Vertices: []drawing.Vertex{{P: pt{X: 10, Y: 10}}, {P: pt{X: 90, Y: 10}}, {P: pt{X: 90, Y: 90}}}}, []pt{{X: 50, Y: 50}, {X: 90, Y: 50}}, []pt{{X: 20, Y: 80}}},
		{"wide", &drawing.Polyline{Style: drawing.Style{LineWidth: 20}, Vertices: []drawing.Vertex{{P: pt{X: 10, Y: 50}}, {P: pt{X: 90, Y: 50}}}}, []pt{{X: 50, Y: 58}, {X: 11, Y: 42}}, []pt{{X: 8, Y: 50}, {X: 50, Y: 62}}},
		// x = 10 + 80t, y = 10 + 80t² as a quadratic and raised to degree 5.
		{"spline", &drawing.Spline{Degree: 2, ControlPoints: []pt{{X: 10, Y: 10}, {X: 50, Y: 10}, {X: 90, Y: 90}}, Knots: []float64{0, 0, 0, 1, 1, 1}}, []pt{{X: 50, Y: 30}, {X: 70, Y: 55}}, []pt{{X: 50, Y: 50}}},
		{"degree 5", &drawing.Spline{Degree: 5, ControlPoints: []pt{{X: 10, Y: 10}, {X: 26, Y: 10}, {X: 42, Y: 18}, {X: 58, Y: 34}, {X: 74, Y: 58}, {X: 90, Y: 90}}, Knots: []float64{3, 3, 3, 3, 3, 3, 7, 7, 7, 7, 7, 7}}, []pt{{X: 50, Y: 30}, {X: 70, Y: 55}}, []pt{{X: 50, Y: 50}}},
		{"polygon spline", &drawing.Spline{Degree: 1, ControlPoints: []pt{{X: 10, Y: 10}, {X: 50, Y: 90}, {X: 90, Y: 10}}, Knots: []float64{0, 0, 1, 2, 2}}, []pt{{X: 30, Y: 50}, {X: 70, Y: 50}}, []pt{{X: 50, Y: 50}}},
		{"hatch with a hole", &drawing.Hatch{Loops: [][]drawing.Vertex{
			{{P: pt{X: 10, Y: 10}}, {P: pt{X: 90, Y: 10}}, {P: pt{X: 90, Y: 90}}, {P: pt{X: 10, Y: 90}}},
			{{P: pt{X: 30, Y: 50}, Bulge: 1}, {P: pt{X: 70, Y: 50}, Bulge: 1}},
		}}, []pt{{X: 20, Y: 20}, {X: 50, Y: 75}, {X: 50, Y: 25}}, []pt{{X: 50, Y: 50}, {X: 50, Y: 65}, {X: 50, Y: 35}, {X: 5, Y: 5}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := at100(t, lines(c.e), Options{})
			// A line on the border of two pixels is grey in both.
			near := func(p pt) (most int) {
				for _, dx := range []float64{-0.5, 0.5} {
					for _, dy := range []float64{-0.5, 0.5} {
						most = max(most, ink(s, p.X+dx, p.Y+dy))
					}
				}
				return
			}
			for _, p := range c.on {
				if near(p) < 90 {
					t.Errorf("nothing at %v", p)
				}
			}
			for _, p := range c.off {
				if near(p) > 10 {
					t.Errorf("something at %v", p)
				}
			}
		})
	}
}

func TestStyles(t *testing.T) {
	red, blue := drawing.Color{R: 255}, drawing.Color{B: 255}
	white, black := gfx.RGB(255, 255, 255), gfx.RGB(0, 0, 0)
	d := &drawing.Drawing{Layers: []drawing.Layer{
		{Name: "Red", ACI: 1}, {Name: "RED", ACI: 5}, {Name: "Off", Off: true}, {Name: "Ice", Frozen: true},
		{Name: "NoPlot", NoPlot: true}, {Name: "True", ACI: 7, Color: blue, TrueColor: true},
	}}
	at := func(o Options, st drawing.Style) gfx.Color {
		t.Helper()
		d.Entities = []drawing.Entity{&drawing.Hatch{Style: st, Loops: [][]drawing.Vertex{{{P: pt{}}, {P: pt{X: 100}}, {P: pt{X: 100, Y: 100}}, {P: pt{Y: 100}}}}}}
		return at100(t, d, o).Pixel(50, 50)
	}
	rgb := func(c drawing.Color) gfx.Color { return gfx.RGB(c.R, c.G, c.B) }
	dark := Options{Background: gfx.RGB(20, 20, 20)}
	for _, c := range []struct {
		name string
		o    Options
		st   drawing.Style
		want gfx.Color
	}{
		{"by layer", Options{}, drawing.Style{Layer: "red", ACI: drawing.ACIByLayer}, rgb(red)},
		{"index", Options{}, drawing.Style{Layer: "red", ACI: 5}, rgb(blue)},
		{"rgb", Options{}, drawing.Style{Color: drawing.Color{R: 1, G: 90, B: 3}}, gfx.RGB(1, 90, 3)},
		{"true colour", Options{}, drawing.Style{ACI: 5, Color: drawing.Color{R: 9, G: 8, B: 200}, TrueColor: true}, gfx.RGB(9, 8, 200)},
		{"index 7 beats true colour", Options{}, drawing.Style{ACI: 7, Color: red, TrueColor: true}, black},
		{"true colour of a layer", Options{}, drawing.Style{Layer: "true", ACI: drawing.ACIByLayer}, rgb(blue)},
		{"7 on white", Options{}, drawing.Style{ACI: 7}, black},
		{"7 on dark", dark, drawing.Style{ACI: 7}, white},
		{"white on white", Options{}, drawing.Style{Color: drawing.Color{R: 255, G: 255, B: 255}}, black},
		{"black on dark", dark, drawing.Style{}, white},
		{"by block", Options{}, drawing.Style{ACI: drawing.ACIByBlock}, black},
		{"no such layer", Options{}, drawing.Style{Layer: "x", ACI: drawing.ACIByLayer}, black},
		{"mono", Options{Mono: true}, drawing.Style{ACI: 1}, black},
		{"off", Options{}, drawing.Style{Layer: "OFF"}, white},
		{"frozen", Options{}, drawing.Style{Layer: "ice"}, white},
		{"not plotted, on screen", Options{}, drawing.Style{Layer: "noplot"}, black},
		{"not plotted", Options{Plot: true}, drawing.Style{Layer: "noplot"}, white},
		{"defpoints", Options{Plot: true}, drawing.Style{Layer: "defpoints"}, white},
		{"show", Options{Show: func(l drawing.Layer) bool { return l.Off }}, drawing.Style{Layer: "off"}, black},
		{"show not", Options{Show: func(l drawing.Layer) bool { return l.Off }}, drawing.Style{Layer: "red"}, white},
	} {
		if got := at(c.o, c.st); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestShowOnce(t *testing.T) {
	d := &drawing.Drawing{Layers: []drawing.Layer{{Name: "A", Locked: true}}}
	for _, l := range []string{"a", "A", "b", "", "0", "B", "a"} {
		d.Entities = append(d.Entities, &drawing.Line{Style: drawing.Style{Layer: l}, P2: pt{X: 1}})
	}
	asked := map[string]int{}
	at100(t, d, Options{Show: func(l drawing.Layer) bool {
		asked[l.Name]++
		if l.Locked != (l.Name == "A") {
			t.Errorf("layer %+v", l)
		}
		return true
	}})
	if len(asked) != 3 || asked["A"] != 1 || asked["b"] != 1 || asked["0"] != 1 {
		t.Errorf("asked for %v", asked)
	}
}

// thick returns how many dark pixels there are above (x, 50).
func thick(s *gfx.Surface, x int) (n float64) {
	for y := range s.H {
		n += float64(255-s.Pixel(x, y).G) / 255
	}
	return n
}

func TestLineweights(t *testing.T) {
	d := &drawing.Drawing{Layers: []drawing.Layer{{Name: "fat", Lineweight: 200}, {Name: "hair", Hairline: true}}}
	for _, c := range []struct {
		name string
		st   drawing.Style
		o    Options
		want float64
	}{
		{"2 mm", drawing.Style{Lineweight: 200}, Options{DPI: 127}, 10},
		{"by layer", drawing.Style{Layer: "FAT", Lineweight: drawing.LineweightByLayer}, Options{DPI: 127}, 10},
		{"default", drawing.Style{}, Options{DPI: 1016}, 10},
		{"by block", drawing.Style{Lineweight: drawing.LineweightByBlock}, Options{DPI: 1016}, 10},
		{"hairline", drawing.Style{Hairline: true}, Options{DPI: 1016}, 1},
		{"hairline of the layer", drawing.Style{Layer: "hair", Lineweight: drawing.LineweightByLayer}, Options{DPI: 1016}, 1},
		{"thinnest", drawing.Style{Lineweight: 5}, Options{MinWidth: 3}, 3},
		{"all thin", drawing.Style{Lineweight: 200}, Options{DPI: 127, Hairlines: true}, 1},
	} {
		d.Entities = []drawing.Entity{&drawing.Line{Style: c.st, P1: pt{X: -50, Y: 50}, P2: pt{X: 150, Y: 50}}}
		if got := thick(at100(t, d, c.o), 50); math.Abs(got-c.want) > 0.1 {
			t.Errorf("%s: %.2f pixels, want %v", c.name, got, c.want)
		}
	}
}

// runs returns the lengths of the dark and light stretches of the row that
// holds y, dark first.
func runs(s *gfx.Surface, y int) (r []int) {
	on := true
	n := 0
	for x := range s.W {
		if d := s.Pixel(x, s.H-1-y).G < 128; d != on {
			r = append(r, n)
			on, n = d, 0
		}
		n++
	}
	return append(r, n)
}

func TestDashes(t *testing.T) {
	d := &drawing.Drawing{
		Linetypes: []drawing.Linetype{
			{Name: "D", Pattern: []float64{10, -10}}, {Name: "DOT", Pattern: []float64{0, -10}},
			{Name: "DD", Pattern: []float64{10, -4, 0, -4}}, {Name: "tiny", Pattern: []float64{1, -1}},
			{Name: "solid", Pattern: []float64{5, 5}}, {Name: "nan", Pattern: []float64{5, math.NaN()}},
			{Name: "speck", Pattern: []float64{0.001, -10}},
		},
		Layers: []drawing.Layer{{Name: "L", Linetype: "d"}},
	}
	line := func(lt string, to float64) drawing.Entity {
		return &drawing.Line{Style: drawing.Style{Linetype: lt}, P1: pt{Y: 50.5}, P2: pt{X: to, Y: 50.5}}
	}
	for _, c := range []struct {
		name string
		e    drawing.Entity
		o    Options
		want []int
	}{
		{"even", line("D", 100), Options{}, []int{5, 10, 10, 10, 10, 10, 10, 10, 10, 10, 5}},
		{"ends in dashes", line("d", 70), Options{}, []int{10, 10, 10, 10, 10, 10, 10, 30}},
		{"dash dot", line("DD", 60), Options{}, []int{8, 4, 1, 4, 10, 4, 1, 4, 10, 4, 1, 4, 8, 40}},
		{"too short", line("D", 19), Options{}, []int{19, 81}},
		{"too fine", line("TINY", 100), Options{}, []int{100}},
		{"fine, enlarged", line("TINY", 100), Options{LinetypeScale: 10}, []int{5, 10, 10, 10, 10, 10, 10, 10, 10, 10, 5}},
		{"no gaps", line("solid", 100), Options{}, []int{100}},
		{"not a number", line("nan", 100), Options{}, []int{100}},
		{"unknown", line("what", 100), Options{}, []int{100}},
		{"continuous", &drawing.Line{Style: drawing.Style{Layer: "L", Linetype: "CONTINUOUS"}, P1: pt{Y: 50.5}, P2: pt{X: 100, Y: 50.5}}, Options{}, []int{100}},
		{"by layer", &drawing.Line{Style: drawing.Style{Layer: "L"}, P1: pt{Y: 50.5}, P2: pt{X: 70, Y: 50.5}}, Options{}, []int{10, 10, 10, 10, 10, 10, 10, 30}},
		// Each segment of a polyline has its own dashes.
		{"polyline", &drawing.Polyline{Style: drawing.Style{Linetype: "D"}, Vertices: []drawing.Vertex{{P: pt{Y: 50.5}}, {P: pt{X: 15, Y: 50.5}}, {P: pt{X: 45, Y: 50.5}}}}, Options{}, []int{25, 10, 10, 55}},
	} {
		d.Entities = []drawing.Entity{c.e}
		got := runs(at100(t, d, c.o), 50)
		ok := len(got) == len(c.want)
		for i := 0; ok && i < len(got); i++ {
			ok = max(got[i]-c.want[i], c.want[i]-got[i]) <= 1
		}
		if !ok {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	// A dash that is no longer than a dot is one, except at the ends, where
	// the rest of the line is.
	for lt, want := range map[string]float64{"DOT": 10, "speck": 18} {
		d.Entities = []drawing.Entity{line(lt, 100)}
		n := 0.0
		s := at100(t, d, Options{})
		for x := range 100 {
			n += float64(ink(s, float64(x), 50)) / 255
		}
		if math.Abs(n-want) > 1 {
			t.Errorf("%s: %v pixels of dots", lt, n)
		}
	}
}

// TestDashedCurves checks that dashes on curves are as long as they should
// be, and that they don't depend on the view.
func TestDashedCurves(t *testing.T) {
	st := drawing.Style{Linetype: "D"}
	d := &drawing.Drawing{Linetypes: []drawing.Linetype{{Name: "D", Pattern: []float64{3, -3}}}}
	for _, e := range []drawing.Entity{
		&drawing.Circle{Style: st, Center: pt{X: 50, Y: 50}, Radius: 40},
		&drawing.Arc{Style: st, Center: pt{X: 50, Y: 50}, Radius: 40, EndAngle: 200},
		&drawing.Ellipse{Style: st, Center: pt{X: 50, Y: 50}, MajorAxis: pt{X: 40, Y: 20}, Ratio: 0.1, EndParam: 2 * math.Pi},
		&drawing.Spline{Style: st, Degree: 3, ControlPoints: []pt{{X: 5, Y: 5}, {X: 5, Y: 90}, {X: 90, Y: 90}, {X: 95, Y: 5}}, Knots: []float64{0, 0, 0, 0, 1, 1, 1, 1}},
	} {
		sum := func(d *drawing.Drawing) (n float64) {
			s, err := Image(bg, d, &Options{Fonts: strokeOnly, View: View{Width: 800, Height: 800, Scale: 8, Center: pt{X: 50, Y: 50}}})
			if err != nil {
				t.Fatal(err)
			}
			for x := range s.W {
				n += thick(s, x)
			}
			return n
		}
		d.Entities = []drawing.Entity{e}
		dashed := sum(d)
		solid := sum(lines(e))
		if r := dashed / solid; r < 0.48 || r > 0.54 {
			t.Errorf("%T: dashes are %.3f of the line", e, r)
		}
		// A close look at a part shows the same as the whole, enlarged.
		v := View{Width: 800, Height: 800, Scale: 8, Center: pt{X: 50, Y: 50}}
		a, err := Image(bg, d, &Options{View: v, Fonts: strokeOnly})
		if err != nil {
			t.Fatal(err)
		}
		w := v.Pan(-300, -300)
		w.Width, w.Height = 200, 200
		w.Center = v.ToDrawing(gfx.Pt(600, 300))
		b, err := Image(bg, d, &Options{View: w, Fonts: strokeOnly})
		if err != nil {
			t.Fatal(err)
		}
		for y := range 200 {
			for x := range 200 {
				if p, q := int(a.Pixel(500+x, 200+y).G), int(b.Pixel(x, y).G); max(p-q, q-p) > 24 {
					t.Fatalf("%T: the part differs at %d, %d: %d, %d", e, x, y, p, q)
				}
			}
		}
	}
}

func TestSheet(t *testing.T) {
	// A sheet of 200 by 100 mm that shows 100 by 100 units: at twice their
	// size, or half of that if the paper is to hold them, in the middle.
	d := &drawing.Drawing{
		Entities: []drawing.Entity{
			&drawing.Polyline{Closed: true, Style: drawing.Style{Lineweight: 100}, Vertices: []drawing.Vertex{{P: pt{X: 1000, Y: 1000}}, {P: pt{X: 1100, Y: 1000}}, {P: pt{X: 1100, Y: 1100}}, {P: pt{X: 1000, Y: 1100}}}},
			&drawing.Line{P1: pt{X: 0, Y: 1050}, P2: pt{X: 5000, Y: 1050}},
		},
		Layouts: []drawing.Layout{{Width: 200, Height: 100, Min: pt{X: 1100, Y: 1100}, Max: pt{X: 1000, Y: 1000}}},
	}
	o := &Options{Sheet: 1, DPI: 25.4 * 4, Fonts: strokeOnly}
	s, err := Image(bg, d, o)
	if err != nil {
		t.Fatal(err)
	}
	if s.W != 800 || s.H != 400 {
		t.Fatalf("%d by %d pixels, want 800 by 400", s.W, s.H)
	}
	if r := runs(s, 100); len(r) != 6 || r[1] != 198 || r[2] != 4 || r[3] != 396 {
		t.Errorf("across the frame: %v", r)
	}
	if min, max, err := Bounds(bg, d, o); err != nil || min != (pt{X: 950, Y: 1000}) || max != (pt{X: 1150, Y: 1100}) {
		t.Errorf("bounds %v, %v, %v", min, max, err)
	}
	// Zoomed out, nothing is drawn beside the paper, and the lines get
	// thinner with it.
	v, err := Fit(bg, d, o)
	if err != nil {
		t.Fatal(err)
	}
	o.View = v.Zoom(gfx.Pt(400, 200), 0.5)
	if s, err = Image(bg, d, o); err != nil {
		t.Fatal(err)
	}
	if r := runs(s, 200); len(r) != 4 || r[1] != 200 || r[2] != 400 {
		t.Errorf("zoomed out: %v", r)
	}
	if n := thick(s, 350); math.Abs(n-3) > 0.1 { // one of 1 pixel, and half of two of 2 on the edge
		t.Errorf("lines are %v pixels thick", n)
	}
}

func TestFit(t *testing.T) {
	d := lines(&drawing.Line{P1: pt{X: 10, Y: 10}, P2: pt{X: 210, Y: 110}})
	for _, c := range []struct {
		o          Options
		w, h, scle float64
	}{
		{Options{}, 1024, 1024.0 / 49 * 25, 1024.0 / 49 * 24 / 100},
		{Options{NoMargin: true, Width: 400}, 400, 200, 2},
		{Options{NoMargin: true, Margin: 50, Height: 400}, 800, 400, 4},
		{Options{Margin: 10, Width: 420, Height: 1000}, 420, 1000, 2},
		{Options{Margin: 10, Scale: 3}, 620, 320, 3},
		{Options{Margin: 10, Scale: 3, Width: 50, Height: 60}, 50, 60, 3},
	} {
		v, err := Fit(bg, d, &c.o)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(v.Width-c.w) > 1e-6*c.w || math.Abs(v.Height-c.h) > 0.01*c.h || math.Abs(v.Scale-c.scle) > 1e-6*c.scle || v.Center != (pt{X: 110, Y: 60}) {
			t.Errorf("%+v: %+v", c.o, v)
		}
	}
	// Drawings with no shape.
	for _, d := range []*drawing.Drawing{{}, lines(&drawing.Line{P1: pt{X: 5, Y: 5}, P2: pt{X: 5, Y: 5}}), lines(&drawing.Line{P2: pt{X: 100}}), lines(&drawing.Line{P2: pt{Y: 1e-9}}), lines(&drawing.Line{P2: pt{X: 5e-324}}), lines(&drawing.Line{P1: pt{X: -9e59}, P2: pt{X: 9e59, Y: 1}})} {
		for _, o := range []Options{{}, {Width: 300}, {Height: 300}, {Width: 30, Height: 3000}} {
			o.Fonts = strokeOnly
			s, err := Image(bg, d, &o)
			if err != nil || s.W < 1 || s.H < 1 {
				t.Errorf("%+v: %v", o, err)
			}
		}
	}
}

func TestView(t *testing.T) {
	v := View{Width: 200, Height: 100, Scale: 2, Center: pt{X: 7, Y: 9}}
	p := gfx.Pt(30, 20)
	q := v.ToDrawing(p)
	if q != (pt{X: 7 - 35, Y: 9 + 15}) || v.ToCanvas(q) != p {
		t.Errorf("%v is %v and back %v", p, q, v.ToCanvas(q))
	}
	if z := v.Zoom(p, 4); z.Scale != 8 || z.ToCanvas(q) != p {
		t.Errorf("zoom: %+v has it at %v", z, z.ToCanvas(q))
	}
	if z := v.Pan(3, 4); z.ToCanvas(q) != gfx.Pt(33, 24) {
		t.Errorf("pan: %v", z.ToCanvas(q))
	}
}

func TestBounds(t *testing.T) {
	d := &drawing.Drawing{
		Layers: []drawing.Layer{{Name: "off", Off: true}},
		Entities: []drawing.Entity{
			&drawing.Arc{Center: pt{X: 10, Y: 10}, Radius: 5, StartAngle: 45, EndAngle: 135},
			&drawing.Line{Style: drawing.Style{Layer: "off"}, P2: pt{X: 1e6}},
			&drawing.Line{P1: pt{X: math.NaN()}, P2: pt{X: 1e6}},
		},
	}
	lo, hi, err := Bounds(bg, d, nil)
	m := 5 * math.Sqrt(0.5)
	if err != nil || lo.Dist(pt{X: 10 - m, Y: 10 + m}) > 1e-5 || hi.Dist(pt{X: 10 + m, Y: 15}) > 1e-5 {
		t.Errorf("%v, %v, %v", lo, hi, err)
	}
	if lo, hi, err = Bounds(bg, &drawing.Drawing{}, nil); err != nil || lo != hi || lo != (pt{}) {
		t.Errorf("empty: %v, %v, %v", lo, hi, err)
	}
}

// TestZoom looks at small parts of large things, where cutting must not show.
func TestZoom(t *testing.T) {
	for _, r := range []float64{1e3, 1e6, 1e9} {
		d := lines(
			&drawing.Circle{Center: pt{X: 50 - r, Y: 50}, Radius: r},     // upright through the middle
			&drawing.Line{P1: pt{X: -r, Y: 50.5}, P2: pt{X: r, Y: 50.5}}, // level
			&drawing.Hatch{Loops: [][]drawing.Vertex{{{P: pt{X: 80 + 2*r, Y: -r}}, {P: pt{X: 80 + 2*r, Y: r}}, {P: pt{X: 80, Y: r}}, {P: pt{X: 80, Y: -r}}}}},                                                                                                                                 // right part
			&drawing.Hatch{Loops: [][]drawing.Vertex{{{P: pt{X: 20, Y: 50}, Bulge: 1}, {P: pt{X: 20 - 2*r, Y: 50}, Bulge: 1}}}},                                                                                                                                                               // left part, a disk
			&drawing.Polyline{Style: drawing.Style{LineWidth: 6}, Closed: true, Vertices: []drawing.Vertex{{P: pt{X: 60, Y: 90}}, {P: pt{X: 60, Y: 90 + 4*r}}, {P: pt{X: 60 - 4*r, Y: 90 + 4*r}}, {P: pt{X: 60 - 4*r, Y: -4 * r}}, {P: pt{X: 60 + r, Y: -4 * r}}, {P: pt{X: 60 + r, Y: 90}}}}, // its corner is a mitre
		)
		s := at100(t, d, Options{})
		if got := runs(s, 30); len(got) != 5 || max(got[0]-20, 20-got[0]) > 1 || max(got[0]+got[1]-50, 50-got[0]-got[1]) > 1 || got[4] != 20 {
			t.Errorf("r %g: row 30 is %v", r, got)
		}
		if ink(s, 40, 50) < 250 || ink(s, 58, 88) < 250 || ink(s, 70, 92) < 250 || ink(s, 70, 95) > 5 {
			t.Errorf("r %g: the line or the corner is wrong", r)
		}
	}
}

func TestText(t *testing.T) {
	d := &drawing.Drawing{TextStyles: []drawing.TextStyle{{Name: "S", FontFile: "txt.shx"}}}
	text := func(e drawing.Text) *gfx.Surface {
		e.TextStyle, e.Value = "S", "HH" // 10 by 6 in the font's units, and an advance of 12
		e.Height = max(e.Height, 24)
		d.Entities = []drawing.Entity{&e}
		return at100(t, d, Options{})
	}
	for _, c := range []struct {
		name           string
		e              drawing.Text
		x0, y0, x1, y1 int
	}{
		{"start", drawing.Text{Insert: pt{X: 10, Y: 20}}, 10, 20, 50, 44},
		{"wide", drawing.Text{Insert: pt{X: 10, Y: 20}, WidthScale: 2}, 10, 20, 90, 44},
		{"right", drawing.Text{Align: pt{X: 90, Y: 20}, HAlign: drawing.AlignRight}, 42, 20, 82, 44},
		{"centre top", drawing.Text{Align: pt{X: 50, Y: 80}, HAlign: drawing.AlignCenter, VAlign: drawing.VAlignTop}, 26, 56, 66, 80},
		{"middle", drawing.Text{Align: pt{X: 50, Y: 50}, HAlign: alignMiddle}, 26, 38, 66, 62},
		{"left middle", drawing.Text{Align: pt{X: 10, Y: 50}, VAlign: drawing.VAlignMiddle}, 10, 38, 50, 62},
		{"bottom", drawing.Text{Align: pt{X: 10, Y: 10}, VAlign: drawing.VAlignBottom}, 10, 17, 50, 41},
		{"upright", drawing.Text{Insert: pt{X: 50, Y: 10}, Rotation: 90}, 26, 10, 50, 50},
		{"fit", drawing.Text{Insert: pt{X: 5, Y: 30}, Align: pt{X: 95, Y: 30}, HAlign: drawing.AlignFit}, 5, 30, 80, 54},
		{"aligned", drawing.Text{Insert: pt{X: 5, Y: 30}, Align: pt{X: 95, Y: 30}, HAlign: alignAligned}, 5, 30, 80, 75},
		{"slanted", drawing.Text{Insert: pt{X: 10, Y: 20}, Oblique: 45}, 10, 20, 74, 44},
	} {
		x0, y0, x1, y1 := inkBox(text(c.e))
		for _, v := range [][2]int{{x0, c.x0}, {y0, c.y0}, {x1, c.x1}, {y1, c.y1}} {
			if max(v[0]-v[1], v[1]-v[0]) > 1 {
				t.Errorf("%s: in %d,%d to %d,%d, want %d,%d to %d,%d", c.name, x0, y0, x1, y1, c.x0, c.y0, c.x1, c.y1)
				break
			}
		}
	}
	// Too small to read, it is still there.
	d.Entities = []drawing.Entity{&drawing.Text{TextStyle: "S", Value: "HELLO HELLO", Height: 1.2, Insert: pt{X: 10, Y: 50}}}
	if s := at100(t, d, Options{}); ink(s, 15, 50) < 40 {
		t.Error("no bar for small text")
	}
	// Close up, a letter is cut to the view.
	d.Entities = []drawing.Entity{&drawing.Text{TextStyle: "S", Value: "I", Height: 6e7, Insert: pt{X: -1e7 + 50, Y: -3e7}}}
	if s := at100(t, d, Options{}); ink(s, 50, 10) < 100 && ink(s, 49, 10) < 100 {
		t.Error("nothing of a huge letter")
	}
}

func TestStrokeFont(t *testing.T) {
	g := strokeGlyphs()
	for r := rune(' '); r < 0x7f; r++ {
		if g[r] == nil {
			t.Errorf("no %q", r)
			continue
		}
		if r != ' ' && len(g[r].lines) == 0 {
			t.Errorf("%q is blank", r)
		}
		for _, l := range g[r].lines {
			for _, s := range l {
				b := s.box()
				if b.min.X < 0 || b.max.X > g[r].advance-strokeGap || b.min.Y < -2 || b.max.Y > 6 {
					t.Errorf("%q reaches %v", r, b)
				}
			}
		}
	}
}

func TestSVG(t *testing.T) {
	d := sample()
	o := &Options{Width: 300, Height: 160, Fonts: strokeOnly}
	var b bytes.Buffer
	if err := WriteSVG(bg, &b, d, o); err != nil {
		t.Fatal(err)
	}
	doc, err := svg.ParseString(b.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	same(t, d, o, func(w, h int) *gfx.Surface { return doc.Rasterize(w, h) })
	if !strings.HasPrefix(b.String(), `<svg xmlns="http://www.w3.org/2000/svg" width="3.125in"`) || strings.Contains(b.String(), "NaN") {
		t.Errorf("%.200s", b.String())
	}
	if err := WriteSVG(bg, failing{}, d, o); !errors.Is(err, errFull) {
		t.Errorf("a writer's error: %v", err)
	}
}

var errFull = errors.New("full")

type failing struct{}

func (failing) Write([]byte) (int, error) { return 0, errFull }

// TestTransform draws in other units, as for a page of a PDF.
func TestTransform(t *testing.T) {
	d := sample()
	same(t, d, &Options{Width: 300, Height: 160, Fonts: strokeOnly}, func(w, h int) *gfx.Surface {
		s := gfx.NewSurface(w+20, h+20)
		s.Translate(10, 10)
		s.Scale(4, 4)
		if err := Draw(bg, s, d, &Options{Width: 75, Height: float64(h) / 4, DPI: DefaultDPI / 4.0, Fonts: strokeOnly}); err != nil {
			t.Fatal(err)
		}
		if s.Transform() != (gfx.Affine{A: 4, D: 4, E: 10, F: 10}) || s.Pixel(5, 5).A != 0 || s.Pixel(w+12, 50).A != 0 {
			t.Error("the canvas is changed outside the picture")
		}
		out := gfx.NewSurface(w, h)
		out.CopyFrom(s, 10, 10, w, h, 0, 0)
		return out
	})
}

// sample has one of everything.
func sample() *drawing.Drawing {
	return &drawing.Drawing{
		Layers:     []drawing.Layer{{Name: "A", ACI: 1, Linetype: "D", Lineweight: 50}},
		Linetypes:  []drawing.Linetype{{Name: "D", Pattern: []float64{10, -4, 0, -4}}},
		TextStyles: []drawing.TextStyle{{Name: "S", FontFile: "simplex.shx"}},
		Entities: []drawing.Entity{
			&drawing.Hatch{Style: drawing.Style{ACI: 3}, Loops: [][]drawing.Vertex{{{P: pt{X: 150, Y: 10}, Bulge: 0.3}, {P: pt{X: 190, Y: 10}}, {P: pt{X: 170, Y: 50}}}, {{P: pt{X: 165, Y: 25}, Bulge: 1}, {P: pt{X: 175, Y: 25}, Bulge: 1}}}},
			&drawing.Polyline{Style: drawing.Style{Layer: "A", ACI: drawing.ACIByLayer, Lineweight: -1}, Closed: true, Vertices: []drawing.Vertex{{P: pt{}}, {P: pt{X: 200}, Bulge: 0.2}, {P: pt{X: 200, Y: 100}}, {P: pt{Y: 100}}}},
			&drawing.Circle{Style: drawing.Style{ACI: 5}, Center: pt{X: 50, Y: 50}, Radius: 30},
			&drawing.Ellipse{Center: pt{X: 50, Y: 50}, MajorAxis: pt{X: 40, Y: 10}, Ratio: 0.4, EndParam: 5},
			&drawing.Spline{Degree: 3, ControlPoints: []pt{{X: 5, Y: 5}, {X: 5, Y: 90}, {X: 90, Y: 90}, {X: 95, Y: 5}, {X: 120, Y: 60}}, Knots: []float64{0, 0, 0, 0, 1, 2, 2, 2, 2}},
			&drawing.Polyline{Style: drawing.Style{LineWidth: 4}, Vertices: []drawing.Vertex{{P: pt{X: 100, Y: 90}}, {P: pt{X: 130, Y: 70}}, {P: pt{X: 100, Y: 70}}}},
			&drawing.Text{TextStyle: "S", Value: "M1 ±5% Ø20 {x}", Height: 8, Insert: pt{X: 80, Y: 55}, Rotation: 10},
		},
	}
}

// same checks that draw makes the picture that Image does, but for edges.
func same(t *testing.T, d *drawing.Drawing, o *Options, draw func(w, h int) *gfx.Surface) {
	t.Helper()
	a, err := Image(bg, d, o)
	if err != nil {
		t.Fatal(err)
	}
	b := draw(a.W, a.H)
	n := 0
	for y := range a.H {
		for x := range a.W {
			p, q := a.Pixel(x, y), b.Pixel(x, y)
			for _, v := range [3]int{int(p.R) - int(q.R), int(p.G) - int(q.G), int(p.B) - int(q.B)} {
				if v > 40 || v < -40 {
					n++
					break
				}
			}
		}
	}
	if n > a.W*a.H/200 {
		t.Errorf("%d pixels of %d differ", n, a.W*a.H)
	}
}

func TestErrors(t *testing.T) {
	d := lines(&drawing.Line{P2: pt{X: 1, Y: 1}})
	d.Layouts = []drawing.Layout{{Width: 1, Height: 1}}
	nan := math.NaN()
	for i, o := range []Options{
		{Sheet: -1}, {Sheet: 2}, {Sheet: 1}, {Width: -1}, {Height: nan}, {Scale: math.Inf(1)}, {DPI: -5}, {Margin: nan}, {Margin: -1},
		{MinWidth: -1}, {LinetypeScale: nan}, {View: View{Scale: 1}}, {View: View{Scale: nan, Width: 1, Height: 1}},
	} {
		if _, err := Image(bg, d, &o); !errors.Is(err, ErrOption) {
			t.Errorf("%d: %v", i, err)
		}
	}
	if _, err := Image(bg, d, &Options{Width: 1e5, Height: 1e5}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a huge picture: %v", err)
	}
	huge := &Options{Width: 1e9, Height: 1e9}
	if _, err := Image(bg, d, huge); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a picture too large for a View: %v", err)
	}
	if _, err := Fit(bg, d, huge); !errors.Is(err, ErrOption) {
		t.Errorf("a View too large: %v", err)
	}
	ctx, cancel := context.WithCancel(bg)
	cancel()
	if _, err := Image(ctx, d, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("Image: %v", err)
	}
	if err := Draw(ctx, gfx.NewSurface(9, 9), d, &Options{View: View{Width: 9, Height: 9, Scale: 1}}); !errors.Is(err, context.Canceled) {
		t.Errorf("Draw: %v", err)
	}
}

// TestDamaged draws what no program should have made.
func TestDamaged(t *testing.T) {
	nan, inf := math.NaN(), math.Inf(1)
	d := &drawing.Drawing{
		Linetypes: []drawing.Linetype{{Name: "D", Pattern: []float64{1e-300, -1e-300}}, {Name: "E", Pattern: []float64{1, -1}}},
		Entities:  []drawing.Entity{nil, (*drawing.Line)(nil), (*drawing.Text)(nil), (*drawing.Hatch)(nil)},
	}
	for _, v := range []float64{0, -1, 1e-310, 1e59, 1e300, nan, inf, -inf} {
		for _, lt := range []string{"", "D", "E"} {
			st := drawing.Style{Linetype: lt, LineWidth: v}
			p := pt{X: v, Y: 1}
			d.Entities = append(d.Entities,
				&drawing.Line{Style: st, P2: p}, &drawing.Circle{Style: st, Radius: v}, &drawing.Circle{Style: st, Center: p, Radius: 1e59},
				&drawing.Arc{Style: st, Radius: 1, StartAngle: v, EndAngle: 5}, &drawing.Arc{Style: st, Radius: 1, EndAngle: v},
				&drawing.Ellipse{Style: st, MajorAxis: p, Ratio: 1, EndParam: 6}, &drawing.Ellipse{Style: st, MajorAxis: pt{X: 1}, Ratio: v, EndParam: 6}, &drawing.Ellipse{Style: st, MajorAxis: pt{X: 1}, Ratio: 1, StartParam: v},
				&drawing.Polyline{Style: st, Closed: true, Vertices: []drawing.Vertex{{P: p, Bulge: v}, {P: pt{X: 5}, Bulge: v}, {}}},
				&drawing.Spline{Style: st, Degree: 1, ControlPoints: []pt{{}, p}, Knots: []float64{0, 0, 1, 1}}, &drawing.Spline{Style: st, Degree: 1, ControlPoints: []pt{{}, {X: 1}}, Knots: []float64{0, 0, v, v}},
				&drawing.Hatch{Style: st, Loops: [][]drawing.Vertex{{{P: p, Bulge: v}, {P: pt{X: 5}, Bulge: v}, {}}, nil, {{}}}},
				&drawing.Text{Style: st, Value: "ab\x00\n\xff", Height: v}, &drawing.Text{Style: st, Value: "ab", Height: 1, WidthScale: v, Rotation: v}, &drawing.Text{Style: st, Value: "ab", Height: 1, Oblique: v}, &drawing.Text{Style: st, Value: "ab", Height: 1, Align: p, HAlign: 5},
			)
		}
	}
	for _, o := range []Options{{Width: 200}, {Width: 200, Scale: 1}, {View: View{Width: 100, Height: 100, Scale: 1e50}}, {View: View{Width: 100, Height: 100, Scale: 1e-50}}} {
		o.Fonts = strokeOnly
		if _, err := Image(bg, d, &o); err != nil {
			t.Errorf("%+v: %v", o, err)
		}
		if err := WriteSVG(bg, &bytes.Buffer{}, d, &o); err != nil {
			t.Errorf("%+v: %v", o, err)
		}
	}
}

// TestWork checks that size alone makes no work: dashes and curves that go on
// far out of the view, or that are too many to draw.
func TestWork(t *testing.T) {
	d := &drawing.Drawing{Linetypes: []drawing.Linetype{{Name: "D", Pattern: []float64{4, -4}}}}
	st := drawing.Style{Linetype: "D"}
	for range 1000 {
		d.Entities = append(d.Entities, &drawing.Line{Style: st, P1: pt{X: -1e11}, P2: pt{X: 1e11, Y: 90}}, &drawing.Circle{Style: st, Center: pt{X: 1e11}, Radius: 1e11}, &drawing.Line{Style: st, P1: pt{X: -1e50}, P2: pt{X: 1e50, Y: 90}})
	}
	o, err := options(d, &Options{Fonts: strokeOnly})
	if err != nil {
		t.Fatal(err)
	}
	p := newPlotter(bg, d, &o)
	p.scale, p.up, p.dev, p.minWidth, p.mm = 1, -1, 1, 1, 4
	p.view = rect{max: pt{X: 100, Y: 100}}
	p.pen.c = gfx.NewSurface(100, 100)
	if err := p.all(); err != nil {
		t.Fatal(err)
	}
	if p.dashed > 100*2000 || p.ticks > 2000*2000 {
		t.Errorf("%d dashes, %d steps", p.dashed, p.ticks)
	}
	p.dashed = maxDashes
	p.entity(&drawing.Line{Style: st, P2: pt{X: 100}})
	if p.dashed != maxDashes {
		t.Error("dashes past the limit")
	}
}

func TestSharedFonts(t *testing.T) {
	d := sample()
	fonts := &Fonts{}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := Image(bg, d, &Options{Width: 100, Fonts: fonts}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
}

func TestMaxPixels(t *testing.T) {
	d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Line{P2: drawing.Point{X: 1, Y: 1}}}}
	for _, c := range []struct {
		side float64
		most int
		fits bool
	}{
		{100, 0, true}, {100, 10000, true}, {100, 9999, false}, {100, -1, true},
		{1e5, 0, false}, {1 << 24, 1000, false},
	} {
		_, err := Image(bg, d, &Options{Width: c.side, Height: c.side, MaxPixels: c.most})
		if c.fits && err != nil || !c.fits && !errors.Is(err, ErrTooLarge) {
			t.Errorf("%v by %v pixels with MaxPixels %d: %v", c.side, c.side, c.most, err)
		}
	}
}
