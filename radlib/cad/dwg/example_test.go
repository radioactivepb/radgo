package dwg_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/dwg"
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
	v, err = dwg.ParseVersion("2018")
	fmt.Println(v, err)
	_, err = dwg.ParseVersion("R14")
	fmt.Println(err)
	// Output:
	// AC1015 <nil>
	// AC1032 <nil>
	// dwg: unsupported: version "R14"
}

// R2004 files hold true colours.
func ExampleWrite_r2004() {
	d := &drawing.Drawing{}
	teal := drawing.Style{Color: drawing.Color{G: 128, B: 129}, TrueColor: true}
	d.Entities = append(d.Entities, &drawing.Line{Style: teal, P2: drawing.Point{X: 10}})
	var buf bytes.Buffer
	if err := dwg.Write(&buf, d, &dwg.Options{Version: dwg.R2004}); err != nil {
		panic(err)
	}
	fmt.Println(string(buf.Bytes()[:6]))
	got, err := dwg.Read(&buf, nil) // Read finds the version itself
	if err != nil {
		panic(err)
	}
	st := got.Entities[0].EntityStyle()
	fmt.Println(st.TrueColor, st.Color)
	// Output:
	// AC1018
	// true {0 128 129}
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

func ExampleRead() {
	d := &drawing.Drawing{Units: drawing.Inches}
	d.EnsureLayer("WIRES", drawing.Color{R: 255})
	d.Entities = append(d.Entities,
		&drawing.Line{Style: drawing.Style{Layer: "WIRES"}, P2: drawing.Point{X: 2}},
		&drawing.Arc{Radius: 1, StartAngle: 0, EndAngle: 90},
	)
	var buf bytes.Buffer
	if err := dwg.Write(&buf, d, nil); err != nil {
		panic(err)
	}
	got, err := dwg.Read(&buf, nil)
	if err != nil {
		panic(err)
	}
	fmt.Println(got.Units, len(got.Layers), len(got.Entities))
	l := got.Entities[0].(*drawing.Line)
	fmt.Println(l.Layer, l.P2)
	// Output:
	// in 2 2
	// WIRES {2 0}
}
