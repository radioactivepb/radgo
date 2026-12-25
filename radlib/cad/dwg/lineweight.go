package dwg

import "git.radon.win/radon/radgo/radlib/cad/drawing"

// Lineweight codes.
//
// The ODA spec gives the size of the lineweight fields (an RC on each
// entity, §20.4.1 p. 107; five bits of the header's flags for
// CELWEIGHT, §9 p. 79; the 0x03E0 bits of a layer's flags, §20.4.54
// p. 161) but not the meaning of their values. A drawing with every
// weight, saved by AutoCAD 2004, gives it: the code is the position of
// the weight in drawing.Lineweights (the standard list, ascending), and
// 29, 30 and 31 are ByLayer, ByBlock and Default. See PROVENANCE.md,
// "Observed". Files of later versions also have 28 on entities; AutoCAD
// writes no weight for them in DXF, which is ByLayer.
const (
	lwCodeNone    = 28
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
	return lwIndex(drawing.NearestLineweight(float64(st.Lineweight) / 100))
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
