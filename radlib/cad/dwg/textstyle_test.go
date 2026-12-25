package dwg_test

import (
	"bytes"
	"fmt"
	"slices"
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

// A bold or italic style names the font file of that face, as AutoCAD 2004
// has it (PROVENANCE.md, "R2004 drawings"), in every version and in a DXF.
func TestFaceFile(t *testing.T) {
	d := &drawing.Drawing{TextStyles: []drawing.TextStyle{
		{Name: "B", FontFile: "arial.ttf", Family: "Arial", Bold: true},
		{Name: "I", FontFile: "times.ttf", Family: "Times New Roman", Italic: true},
		{Name: "R", FontFile: "times.ttf", Family: "Times New Roman"},
		{Name: "O", FontFile: "other.ttf", Family: "Other", Bold: true, Italic: true},
	}}
	check := func(name string, got *drawing.Drawing, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(name, err)
		}
		want := slices.Clone(d.TextStyles)
		want[0].FontFile, want[1].FontFile = "arialbd.ttf", "timesi.ttf"
		if !slices.Equal(got.TextStyles, want) {
			t.Errorf("%s: styles %+v, want %+v", name, got.TextStyles, want)
		}
	}
	for _, v := range []dwg.Version{dwg.R2000, dwg.R2004, dwg.R2007, dwg.R2010, dwg.R2013, dwg.R2018} {
		var b bytes.Buffer
		if err := dwg.Write(&b, d, &dwg.Options{Version: v}); err != nil {
			t.Fatal(err)
		}
		got, err := dwg.Read(&b, nil)
		check(fmt.Sprint(v), got, err)
	}
	var b bytes.Buffer
	if err := dxf.Write(&b, d, nil); err != nil {
		t.Fatal(err)
	}
	got, err := dxf.Read(&b, nil)
	check("DXF", got, err)
}
