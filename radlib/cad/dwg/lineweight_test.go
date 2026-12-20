package dwg

import (
	"bytes"
	"fmt"
	"testing"

	"git.radon.win/radon/radlib-go/v2/cad/drawing"
	"git.radon.win/radon/radlib-go/v2/cad/dxf"
)

// TestLineweightContract pins what callers see of lineweights, in
// drawing.Style terms only (1/100 mm, ByLayer, ByBlock, the default
// and Hairline), independent of the codes stored in the file. The
// codes are unverified placeholders (issue #15); when the calibration
// run settles them only lineweight.go changes, and this test must pass
// unchanged. It checks Write then Read against the values written out
// here and against cad/dxf's Write then Read of the same styles.
func TestLineweightContract(t *testing.T) {
	type want struct {
		lw       int
		hairline bool
	}
	cases := []struct {
		in   drawing.Style
		want want
	}{
		{drawing.Style{Lineweight: drawing.LineweightByLayer}, want{drawing.LineweightByLayer, false}},
		{drawing.Style{Lineweight: drawing.LineweightByBlock}, want{drawing.LineweightByBlock, false}},
		{drawing.Style{}, want{0, false}},                                // the default weight
		{drawing.Style{Lineweight: -3}, want{0, false}},                  // DXF's "default" code
		{drawing.Style{Lineweight: -50}, want{0, false}},                 // below -3: the default
		{drawing.Style{Hairline: true}, want{0, true}},                   // 0.00 mm
		{drawing.Style{Lineweight: 26}, want{25, false}},                 // nearest standard weight
		{drawing.Style{Lineweight: 1000}, want{211, false}},              // past the largest
		{drawing.Style{Lineweight: 25, Hairline: true}, want{25, false}}, // Hairline only affects 0
	}
	for _, w := range drawing.Lineweights()[1:] {
		cases = append(cases, struct {
			in   drawing.Style
			want want
		}{drawing.Style{Lineweight: w}, want{w, false}})
	}

	d := &drawing.Drawing{Units: drawing.Millimeters}
	for i, c := range cases {
		st := c.in
		st.ACI = drawing.ACIByLayer
		d.Entities = append(d.Entities, &drawing.Line{Style: st, P2: drawing.Point{X: 1, Y: float64(i)}})
	}

	var bw bytes.Buffer
	if err := Write(&bw, d, nil); err != nil {
		t.Fatal(err)
	}
	fromDWG, err := Read(&bw, nil)
	if err != nil {
		t.Fatal(err)
	}
	var bx bytes.Buffer
	if err := dxf.Write(&bx, d, nil); err != nil {
		t.Fatal(err)
	}
	fromDXF, err := dxf.Read(&bx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(fromDWG.Entities) != len(cases) || len(fromDXF.Entities) != len(cases) {
		t.Fatalf("entities: dwg %d, dxf %d, want %d", len(fromDWG.Entities), len(fromDXF.Entities), len(cases))
	}
	for i, c := range cases {
		name := fmt.Sprintf("Lineweight %d Hairline %v", c.in.Lineweight, c.in.Hairline)
		g := fromDWG.Entities[i].EntityStyle()
		x := fromDXF.Entities[i].EntityStyle()
		if got := (want{g.Lineweight, g.Hairline}); got != c.want {
			t.Errorf("%s: DWG reads back %+v, want %+v", name, got, c.want)
		}
		if g.Lineweight != x.Lineweight || g.Hairline != x.Hairline {
			t.Errorf("%s: DWG reads back %d/%v, DXF %d/%v", name, g.Lineweight, g.Hairline, x.Lineweight, x.Hairline)
		}
	}
}
