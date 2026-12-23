package drawing_test

import (
	"bytes"
	"fmt"
	"image/color"
	"math"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/dxf"
)

func Example() {
	d := &drawing.Drawing{Units: drawing.Millimeters}
	d.EnsureLayer("WIRES", drawing.Color{R: 255})
	d.Entities = append(d.Entities,
		&drawing.Line{Style: drawing.Style{Layer: "WIRES"}, P2: drawing.Point{X: 100}},
		&drawing.Circle{Style: drawing.Style{Layer: "WIRES"}, Center: drawing.Point{X: 50, Y: 50}, Radius: 10},
	)
	fmt.Println(len(d.Layers), len(d.Entities), d.Units)
	// Output: 1 2 mm
}

func ExampleNearestACI() {
	fmt.Println(drawing.NearestACI(drawing.Color{R: 250, G: 10, B: 10}))
	fmt.Println(drawing.NearestACI(drawing.Color{}))
	// Output:
	// 1
	// 7
}

func ExampleBulgeArc() {
	// A quarter circle from (1,0) to (0,1), counter-clockwise: the bulge
	// is tan(90°/4).
	c, r, a1, a2 := drawing.BulgeArc(drawing.Point{X: 1}, drawing.Point{Y: 1}, math.Tan(math.Pi/8))
	round := func(x float64) float64 { return math.Round(x*1e6)/1e6 + 0 }
	fmt.Println(round(c.X), round(c.Y), round(r), round(a1), round(a2))
	// Output: 0 0 1 0 90
}

// A drawing written with cad/dxf and read back.
func Example_writeDXF() {
	d := &drawing.Drawing{Units: drawing.Millimeters}
	d.EnsureLayer("WIRES", drawing.Color{R: 255})
	d.Entities = append(d.Entities,
		&drawing.Line{Style: drawing.Style{Layer: "WIRES"}, P2: drawing.Point{X: 100}},
		// Left out by the writer: a circle needs a positive radius.
		&drawing.Circle{Center: drawing.Point{X: 50, Y: 50}},
	)
	var buf bytes.Buffer
	if err := dxf.Write(&buf, d, nil); err != nil {
		fmt.Println(err)
		return
	}
	back, err := dxf.Read(&buf, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	l := back.Entities[0].(*drawing.Line)
	fmt.Println(len(back.Entities), l.Layer, l.P2.X, back.Units)
	// Output: 1 WIRES 100 mm
}

// A closed polyline with one arc segment: a 10 x 10 square whose top
// edge is a half circle bulging upwards.
func Example_polyline() {
	pl := &drawing.Polyline{
		Closed: true,
		Vertices: []drawing.Vertex{
			{P: drawing.Point{X: 0, Y: 0}},
			{P: drawing.Point{X: 10, Y: 0}},
			// From (10,10) to (0,10) counter-clockwise: the arc goes
			// over the top. Bulge 1 is a half circle.
			{P: drawing.Point{X: 10, Y: 10}, Bulge: 1},
			{P: drawing.Point{X: 0, Y: 10}},
		},
	}
	v := pl.Vertices[2]
	c, r, a1, a2 := drawing.BulgeArc(v.P, pl.Vertices[3].P, v.Bulge)
	fmt.Println(c, r, a1, a2)
	// Output: {5 10} 5 0 180
}

// A chain of two cubic Bézier segments stored as a Spline.
func Example_bezierSpline() {
	s := &drawing.Spline{
		Degree: 3,
		ControlPoints: []drawing.Point{
			{X: 0, Y: 0}, {X: 1, Y: 2}, {X: 3, Y: 2}, {X: 4, Y: 0}, // first segment
			{X: 5, Y: -2}, {X: 7, Y: -2}, {X: 8, Y: 0}, // second, sharing (4,0)
		},
		Knots: []float64{0, 0, 0, 0, 1, 1, 1, 2, 2, 2, 2},
	}
	fmt.Println(len(s.Knots) == len(s.ControlPoints)+s.Degree+1)
	// Output: true
}

// Colours: a true colour with its nearest index for programs that show
// only indexes.
func ExampleStyle() {
	orange := drawing.Color{R: 255, G: 128}
	st := drawing.Style{
		Layer:      "OUTLINE",
		Color:      orange,
		ACI:        drawing.NearestACI(orange),
		TrueColor:  true,
		Lineweight: drawing.NearestLineweight(0.3), // 0.30 mm
	}
	fmt.Println(st.ACI, drawing.ACIColor(st.ACI), st.Lineweight)
	// Output: 30 {255 127 0} 30
}

func ExampleDrawing_EnsureLayer() {
	var d drawing.Drawing
	d.EnsureLayer("TEXT", drawing.Color{G: 255})
	d.EnsureLayer("TEXT", drawing.Color{B: 255}) // exists: kept as it was
	d.EnsureLayer("text", drawing.Color{B: 255}) // names are compared exactly
	for _, l := range d.Layers {
		fmt.Println(l.Name, l.Color)
	}
	// Output:
	// TEXT {0 255 0}
	// text {0 0 255}
}

// A layer that gives its entities a 0.50 mm weight and a dashed line, in a
// file and back. The entity takes all three from its layer.
func ExampleLayer() {
	d := &drawing.Drawing{
		Linetypes: []drawing.Linetype{{Name: "DASHED", Pattern: []float64{5, -3}}},
		Layers: []drawing.Layer{
			{Name: "WALLS", ACI: 1, Lineweight: 50, Linetype: "DASHED"},
			{Name: "NOTES", ACI: 3, NoPlot: true},
		},
	}
	byLayer := drawing.Style{Layer: "WALLS", ACI: drawing.ACIByLayer, Lineweight: drawing.LineweightByLayer}
	d.Entities = append(d.Entities, &drawing.Line{Style: byLayer, P2: drawing.Point{X: 100}})

	var buf bytes.Buffer
	if err := dxf.Write(&buf, d, nil); err != nil {
		fmt.Println(err)
		return
	}
	back, err := dxf.Read(&buf, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, l := range back.Layers {
		fmt.Printf("%s: ACI %d, weight %d, linetype %q, plots %v\n", l.Name, l.ACI, l.Lineweight, l.Linetype, !l.NoPlot)
	}
	fmt.Println(back.Entities[0].EntityStyle().Lineweight == drawing.LineweightByLayer)
	// Output:
	// 0: ACI 7, weight 0, linetype "", plots true
	// WALLS: ACI 1, weight 50, linetype "DASHED", plots true
	// NOTES: ACI 3, weight 0, linetype "", plots false
	// true
}

func ExampleUnits_PerPoint() {
	// A PDF line 72 points (one inch) long, in each unit.
	for _, u := range []drawing.Units{drawing.Millimeters, drawing.Inches, drawing.Points} {
		fmt.Printf("%.1f %v\n", 72*u.PerPoint(), u)
	}
	// Output:
	// 25.4 mm
	// 1.0 in
	// 72.0 pt
}

func ExampleACIColor() {
	fmt.Println(drawing.ACIColor(1), drawing.ACIColor(7), drawing.ACIColor(11), drawing.ACIColor(256))
	// Output: {255 0 0} {255 255 255} {255 127 127} {0 0 0}
}

func ExampleBaseACI() {
	fmt.Println(drawing.BaseACI(drawing.Color{R: 200, G: 40, B: 30}), drawing.BaseACI(drawing.Color{R: 20, G: 20, B: 20}))
	// Output: 1 7
}

func ExampleIsBlackOrWhite() {
	fmt.Println(
		drawing.IsBlackOrWhite(drawing.Color{}, 250),
		drawing.IsBlackOrWhite(drawing.Color{R: 252, G: 252, B: 252}, 250),
		drawing.IsBlackOrWhite(drawing.Color{R: 10, G: 10, B: 10}, 250),
	)
	// Output: true true false
}

func ExampleColorOf() {
	// Half-transparent white is composited over black.
	fmt.Println(drawing.ColorOf(color.NRGBA{R: 255, G: 255, B: 255, A: 128}))
	// Output: {128 128 128}
}

func ExampleNearestLineweight() {
	fmt.Println(drawing.NearestLineweight(0.01), drawing.NearestLineweight(0.26), drawing.NearestLineweight(0.5))
	fmt.Println(len(drawing.Lineweights()))
	// Output:
	// 5 25 50
	// 24
}
