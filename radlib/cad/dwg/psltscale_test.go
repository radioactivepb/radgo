package dwg

import (
	"bytes"
	"regexp"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/dxf"
)

// cad/dxf writes $PSLTSCALE 0: a linetype's dashes have the lengths of the
// drawing units on a sheet too, whatever the viewport's scale. A DWG of the
// same drawing must say the same. With 1, a sheet at 1:48 shows the dashes
// 48 times as long as the DXF's sheet does.
func TestPaperSpaceLinetypeScale(t *testing.T) {
	var w bitWriter
	writeHeaderVars(&w, &headerVars{h: &fixedHandles{}, sheet: &sheet{}})
	r := &bitReader{b: w.bytes()}
	for range 4 { // the unknowns of the spec
		r.bd()
	}
	for range 4 {
		r.text()
	}
	r.bl()
	r.bl()
	r.handle()
	// DIMASO, DIMSHO, PLINEGEN, ORTHOMODE, REGENMODE, FILLMODE, QTEXTMODE
	for range 7 {
		r.bit()
	}
	if r.bit() {
		t.Error("PSLTSCALE is 1 in the DWG and 0 in the DXF")
	}
}

// Each sheet has the setting once more, in the flags of its LAYOUT.
// verifyObject checks them in every DWG of the tests.
func TestSheetLinetypeScale(t *testing.T) {
	d := &drawing.Drawing{Max: drawing.Point{X: 10, Y: 10}}
	for range 3 {
		d.Layouts = append(d.Layouts, drawing.Layout{Width: 100, Height: 100, Max: drawing.Point{X: 10, Y: 10}})
	}
	var b bytes.Buffer
	if err := dxf.Write(&b, d, nil); err != nil {
		t.Fatal(err)
	}
	var flags []string
	for _, m := range regexp.MustCompile(`AcDbLayout\r?\n *1\r?\n(.*?)\r?\n *70\r?\n *(\d)`).FindAllStringSubmatch(b.String(), -1) {
		flags = append(flags, m[1]+" "+m[2])
	}
	if want := []string{"Model 1", "Layout1 0", "Layout2 0", "Layout3 0"}; !slices.Equal(flags, want) {
		t.Errorf("DXF: layout flags %q, want %q", flags, want)
	}
}
