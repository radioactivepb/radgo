package drawing_test

import (
	"fmt"
	"math"

	"git.radon.win/radon/radlib-go/cad/drawing"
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
