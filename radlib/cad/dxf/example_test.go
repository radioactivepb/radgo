package dxf_test

import (
	"bytes"
	"fmt"

	"git.radon.win/radon/radlib-go/v2/cad/drawing"
	"git.radon.win/radon/radlib-go/v2/cad/dxf"
)

func Example() {
	d := &drawing.Drawing{Units: drawing.Millimeters}
	d.EnsureLayer("WIRES", drawing.Color{R: 255})
	d.Entities = append(d.Entities,
		&drawing.Line{Style: drawing.Style{Layer: "WIRES"}, P2: drawing.Point{X: 100}},
		&drawing.Text{Insert: drawing.Point{Y: 5}, Height: 2.5, Value: "M1"},
	)
	var buf bytes.Buffer
	if err := dxf.Write(&buf, d, &dxf.WriteOptions{Version: dxf.R2000}); err != nil {
		panic(err)
	}
	back, err := dxf.Read(&buf, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(len(back.Entities), back.Entities[1].(*drawing.Text).Value)
	// Output: 2 M1
}

func ExampleParseVersion() {
	v, err := dxf.ParseVersion("r2018")
	fmt.Println(v, err)
	// Output: AC1032 <nil>
}
