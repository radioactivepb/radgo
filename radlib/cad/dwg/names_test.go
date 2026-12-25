package dwg_test

import (
	"bytes"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/dwg"
	"git.radon.win/radon/radgo/radlib/cad/dxf"
)

// A character that AutoCAD does not allow in a name becomes an underscore,
// in a DWG as in a DXF, and names that are then the same are one.
func TestCleanNames(t *testing.T) {
	for _, r := range "<>/\\\":;?*|,=`" {
		raw, want := " A"+string(r)+"B ", "A_B"
		d := &drawing.Drawing{
			Layers:     []drawing.Layer{{Name: raw, Linetype: raw}, {Name: "a_b"}, {Name: "  "}},
			Linetypes:  []drawing.Linetype{{Name: raw, Pattern: []float64{3, -2}}, {Name: " "}},
			TextStyles: []drawing.TextStyle{{Name: raw, FontFile: "arial.ttf"}, {Name: " ", FontFile: "arial.ttf"}},
			Entities: []drawing.Entity{&drawing.Text{Style: drawing.Style{Layer: raw, Linetype: raw}, Height: 1, Value: "x", TextStyle: raw},
				&drawing.Line{Style: drawing.Style{Layer: "N" + string(r)}, P2: drawing.Point{X: 1}}},
			Layouts: []drawing.Layout{{Name: raw, Width: 100, Height: 100, Max: drawing.Point{X: 10, Y: 10}}},
		}
		var x bytes.Buffer
		if err := dxf.Write(&x, d, nil); err != nil {
			t.Fatal(err)
		}
		fromDXF, err := dxf.Read(&x, nil)
		if err != nil {
			t.Fatal(err)
		}
		read := map[string]*drawing.Drawing{"DXF": fromDXF}
		for _, v := range []dwg.Version{dwg.R2000, dwg.R2004, dwg.R2007, dwg.R2010, dwg.R2013, dwg.R2018} {
			var w bytes.Buffer
			if err := dwg.Write(&w, d, &dwg.Options{Version: v}); err != nil {
				t.Fatal(err)
			}
			if read["DWG "+string(v)], err = dwg.Read(&w, nil); err != nil {
				t.Fatal(err)
			}
		}
		for kind, got := range read {
			var layers []string
			for _, l := range got.Layers {
				layers = append(layers, l.Name)
			}
			te, ok := got.Entities[0].(*drawing.Text)
			if !ok || len(got.Linetypes) != 1 || len(got.TextStyles) != 1 || len(got.Layouts) != 1 || len(layers) < 3 {
				t.Fatalf("%s, %q: %+v", kind, r, got)
			}
			if layers[1] != want || got.Layers[1].Linetype != want || got.Linetypes[0].Name != want || got.TextStyles[0].Name != want || got.Layouts[0].Name != want {
				t.Errorf("%s, %q: layers %q, %+v, %+v, %+v", kind, r, layers, got.Linetypes, got.TextStyles, got.Layouts)
			}
			if te.Layer != want || te.Linetype != want || te.TextStyle != want || got.Entities[1].EntityStyle().Layer != "N_" {
				t.Errorf("%s, %q: %+v, %+v", kind, r, te, got.Entities[1])
			}
		}
	}
}
