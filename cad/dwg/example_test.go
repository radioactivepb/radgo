package dwg_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"git.radon.win/radon/radlib-go/cad/drawing"
	"git.radon.win/radon/radlib-go/cad/dwg"
)

func Example() {
	d := &drawing.Drawing{Units: drawing.Millimeters, Max: drawing.Point{X: 100, Y: 10}}
	d.EnsureLayer("WIRES", drawing.Color{R: 255})
	d.Entities = append(d.Entities,
		&drawing.Line{Style: drawing.Style{Layer: "WIRES"}, P2: drawing.Point{X: 100}},
		&drawing.Text{Insert: drawing.Point{Y: 5}, Height: 2.5, Value: "M1"},
	)
	var buf bytes.Buffer
	if err := dwg.Write(&buf, d, &dwg.Options{Version: dwg.R2000}); err != nil {
		panic(err)
	}
	fmt.Println(string(buf.Bytes()[:6]))
	// Output: AC1015
}

func ExampleParseVersion() {
	v, err := dwg.ParseVersion("r2000")
	fmt.Println(v, err)
	_, err = dwg.ParseVersion("R2018")
	fmt.Println(err)
	// Output:
	// AC1015 <nil>
	// dwg: unsupported: version "R2018"
}

func ExampleWriteFile() {
	d := &drawing.Drawing{Units: drawing.Inches}
	d.Entities = append(d.Entities, &drawing.Circle{Center: drawing.Point{X: 1, Y: 1}, Radius: 0.5})
	dir, err := os.MkdirTemp("", "dwg")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "circle.dwg")
	// The file appears only when it has been written completely.
	if err := dwg.WriteFile(path, d, nil); err != nil {
		panic(err)
	}
	b, _ := os.ReadFile(path)
	fmt.Println(string(b[:6]))
	// Output: AC1015
}
