package dwg

import "git.radon.win/radon/radlib-go/v2/cad/drawing"

// Lineweight codes.
//
// UNVERIFIED. The ODA spec gives the size of the lineweight fields (an
// RC on each entity, §20.4.1 p. 107; five bits of the header's flags
// for CELWEIGHT, §9 p. 79; the 0x03E0 bits of a layer's flags,
// §20.4.54 p. 161) but not the meaning of their values. A five-bit
// field cannot hold the DXF values (up to 211), so the values are codes.
// Until a black-box check in AutoCAD fixes the table (see
// calibration_test.go), this package uses the position of the weight in
// drawing.Lineweights (the standard list, ascending) as the code, and
// the three highest five-bit codes (29, 30, 31) for ByLayer, ByBlock and
// Default. Those three are this package's own placeholder, not taken
// from the spec or any other source. See PROVENANCE.md.
const (
	lwCodeByLayer = 29
	lwCodeByBlock = 30
	lwCodeDefault = 31
)

// lineweightCode returns the code stored for a Style's lineweight.
func lineweightCode(st *drawing.Style) byte {
	switch {
	case st.Lineweight == drawing.LineweightByLayer:
		return lwCodeByLayer
	case st.Lineweight == drawing.LineweightByBlock:
		return lwCodeByBlock
	case st.Lineweight == 0 && st.Hairline:
		return lwIndex(0)
	case st.Lineweight <= 0:
		return lwCodeDefault
	}
	return lwIndex(st.Lineweight)
}

// lwIndex returns the code of the standard weight nearest to w
// (1/100 mm).
func lwIndex(w int) byte {
	best, bestD := 0, -1
	for i, v := range drawing.Lineweights() {
		d := v - w
		if d < 0 {
			d = -d
		}
		if bestD < 0 || d < bestD {
			best, bestD = i, d
		}
	}
	return byte(best)
}
