package dwg_test

import (
	"bytes"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/dwg"
	"git.radon.win/radon/radgo/radlib/cad/dxf"
)

// A text whose style the drawing does not list has the Standard style, in a
// DWG as in a DXF, and no style is added.
func TestUnlistedTextStyle(t *testing.T) {
	d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Text{Height: 1, Value: "a", TextStyle: "missing"}}}
	var x, y bytes.Buffer
	if err := dxf.Write(&x, d, nil); err != nil {
		t.Fatal(err)
	}
	if err := dwg.Write(&y, d, nil); err != nil {
		t.Fatal(err)
	}
	a, err := dxf.Read(&x, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := dwg.Read(&y, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s, w := a.Entities[0].(*drawing.Text).TextStyle, b.Entities[0].(*drawing.Text).TextStyle; s != w {
		t.Errorf("style is %q in the DXF, %q in the DWG", s, w)
	}
	if len(a.TextStyles) != len(b.TextStyles) {
		t.Errorf("styles %+v in the DXF, %+v in the DWG", a.TextStyles, b.TextStyles)
	}
}
