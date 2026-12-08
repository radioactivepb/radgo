package dwg_test

import (
	"bytes"
	"fmt"

	"git.radon.win/radon/radlib-go/cad/drawing"
	"git.radon.win/radon/radlib-go/cad/dwg"
)

func Example() {
	d := &drawing.Drawing{Units: drawing.Millimeters}
	d.EnsureLayer("WIRES", drawing.Color{R: 255})
	d.Entities = append(d.Entities,
		&drawing.Line{Style: drawing.Style{Layer: "WIRES"}, P2: drawing.Point{X: 100}},
		&drawing.Circle{Center: drawing.Point{X: 50, Y: 20}, Radius: 5},
	)
	var buf bytes.Buffer
	if err := dwg.Write(&buf, d, nil); err != nil {
		panic(err)
	}
	fmt.Println(buf.String()[:6])
	// Output: AC1015
}
