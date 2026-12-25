package render

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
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
