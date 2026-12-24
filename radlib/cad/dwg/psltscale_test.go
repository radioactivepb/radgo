package dwg

import "testing"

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
