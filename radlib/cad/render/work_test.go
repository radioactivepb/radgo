package render

import (
	"bytes"
	"errors"
	"io"
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// A small file can stand for any number of lines on top of each other. Only
// so much of that is painted, and the error says so.
func TestWorkLimit(t *testing.T) {
	defer func(n int64) { baseWork = n }(baseWork)
	baseWork = 1 << 16

	line := &drawing.Line{P2: pt{X: 100, Y: 75}}
	solid := &drawing.Hatch{Loops: [][]drawing.Vertex{{{P: pt{}}, {P: pt{X: 100}}, {P: pt{X: 100, Y: 75}}, {P: pt{Y: 75}}}}}
	spline := &drawing.Spline{Degree: maxDegree}
	for i := range 100 {
		spline.ControlPoints = append(spline.ControlPoints, pt{X: float64(i), Y: float64(i % 7 * 10)})
	}
	for i := range len(spline.ControlPoints) + maxDegree + 1 {
		spline.Knots = append(spline.Knots, float64(i))
	}
	o := &Options{Width: 200, Height: 150}
	for name, e := range map[string]drawing.Entity{"lines": line, "fills": solid, "splines": spline} {
		d := &drawing.Drawing{}
		for range 20000 {
			d.Entities = append(d.Entities, e)
		}
		img, err := Image(bg, d, o)
		if !errors.Is(err, ErrTooLarge) || img == nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if x0, _, x1, _ := inkBox(img); x1 <= x0 {
			t.Errorf("%s: nothing of the drawing", name)
		}
		if err := Draw(bg, img, d, o); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s, Draw: %v", name, err)
		}
		// The measure of what is drawn gives no error.
		if _, _, err := Bounds(bg, d, &Options{}); err != nil {
			t.Errorf("%s, Bounds: %v", name, err)
		}
	}

	// An SVG that is cut short is still a whole document.
	d := &drawing.Drawing{}
	for range 20000 {
		d.Entities = append(d.Entities, &drawing.Text{Height: 70, Value: "W@", Insert: pt{}})
	}
	var b bytes.Buffer
	if err := WriteSVG(bg, &b, d, o); !errors.Is(err, ErrTooLarge) {
		t.Errorf("WriteSVG: %v", err)
	}
	if !strings.HasSuffix(b.String(), "</svg>\n") {
		t.Error("the SVG has no end")
	}
	if err := WriteSVG(bg, io.Discard, &drawing.Drawing{Entities: d.Entities[:100]}, o); err != nil {
		t.Errorf("a small drawing: %v", err)
	}
}

// Work that few pixels show is counted too: the curves of huge circles, which
// are measured for their dashes, and the ends of the tiny pieces of a very
// wide line. Drawings of them took a minute or two within the allowance.
func TestHiddenWork(t *testing.T) {
	defer func(n int64) { baseWork = n }(baseWork)
	baseWork = 1 << 20
	huge := &drawing.Circle{Center: pt{X: 1e30}, Radius: 1e30}
	dashed := *huge
	dashed.Linetype = "D"
	zigzag := &drawing.Polyline{Style: drawing.Style{LineWidth: 700}}
	for i := range 1000 {
		zigzag.Vertices = append(zigzag.Vertices, drawing.Vertex{P: pt{X: 100 + float64(i%2)/10, Y: 100 + float64(i%2)/10}})
	}
	o := &Options{View: View{Scale: 1, Center: pt{X: 100, Y: 75}, Width: 200, Height: 150}}
	for name, e := range map[string]drawing.Entity{"circles": huge, "dashed circles": &dashed, "zigzags": zigzag} {
		d := &drawing.Drawing{Linetypes: []drawing.Linetype{{Name: "D", Pattern: []float64{5, -5}}}}
		for range 1000 {
			d.Entities = append(d.Entities, e)
		}
		if err := Draw(bg, gfx.NewSurface(200, 150), d, o); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The allowance grows with the points of the entities, not only with their
// number: a few contour lines can have a great many.
func TestWorkByPoints(t *testing.T) {
	defer func(n int64) { baseWork = n }(baseWork)
	baseWork = 1 << 10
	contour := &drawing.Polyline{}
	area := &drawing.Hatch{Loops: [][]drawing.Vertex{nil}}
	for i := range 200000 {
		a := float64(i) / 200000 * 200 * math.Pi
		r := 20 + float64(i)/200000*50
		contour.Vertices = append(contour.Vertices, drawing.Vertex{P: pt{X: r * math.Cos(a), Y: r * math.Sin(a)}})
	}
	area.Loops[0] = contour.Vertices
	d := &drawing.Drawing{Entities: []drawing.Entity{contour, area}}
	if _, err := Image(bg, d, &Options{Width: 100, Height: 100}); err != nil {
		t.Error(err)
	}
	if err := WriteSVG(bg, io.Discard, d, &Options{Width: 100, Height: 100}); err != nil {
		t.Errorf("SVG: %v", err)
	}
}

// A hatch that is cut off on its way would be of another shape.
func TestCutHatch(t *testing.T) {
	defer func(n int64) { baseWork = n }(baseWork)
	baseWork = 1 << 10
	loop := []drawing.Vertex{{P: pt{X: 10, Y: 10}}}
	for i := range 10000 { // up and down along the lower edge, and then the rest
		loop = append(loop, drawing.Vertex{P: pt{X: 10 + float64(i%2)*80, Y: 10}})
	}
	loop = append(loop, drawing.Vertex{P: pt{X: 90, Y: 90}}, drawing.Vertex{P: pt{X: 10, Y: 90}})
	d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Hatch{Loops: [][]drawing.Vertex{loop, loop[:9000]}}}}
	img, err := Image(bg, d, &Options{View: View{Scale: 1, Center: pt{X: 50, Y: 50}, Width: 100, Height: 100}})
	if !errors.Is(err, ErrTooLarge) {
		t.Fatal(err)
	}
	if x0, _, x1, _ := inkBox(img); x1 > x0 {
		t.Error("a part of a hatch is drawn")
	}
}
