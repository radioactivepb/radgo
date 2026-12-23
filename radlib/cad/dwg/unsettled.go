package dwg

import "git.radon.win/radon/radgo/radlib/cad/drawing"

// What the ODA spec leaves open, or says in two ways, and that no file of
// AutoCAD has settled yet, nearly all of it about R2004. Each choice is made
// here and nowhere else, and listed under "Open in R2004" in PROVENANCE.md.

// lzOffsetBias is what is added to an offset field of a copy to get the
// distance back from the current position (§4.7 pp. 32-34). The spec
// adds nothing, but then the field 0, which every form can hold, means a
// copy of the byte about to be written. R2007's variant adds 1
// (§5.10.2 pp. 56-57).
const lzOffsetBias = 1

// lzRunsOnly makes Write use only copies inside a run of one byte value.
// They give the same data whether lzOffsetBias is 0 or 1, so a wrong
// lzOffsetBias cannot damage a file. It costs file size: when the bias
// is known, set this to false.
const lzRunsOnly = true

// The first byte of a CMC's 32-bit value (§2.11 p. 13). The spec calls all
// of it "RGB value" and does not say how ByLayer, ByBlock or a colour
// index is stored in it. These are the codes the same page gives for the
// first byte of a transparency, with the free one, 2, for RGB.
const (
	cmcByLayer = 0
	cmcByBlock = 1
	cmcRGB     = 2
	cmcIndex   = 3 // the index is the last byte
)

// rgbValue is the 32-bit value of a true colour.
func rgbValue(c drawing.Color) uint32 {
	return cmcRGB<<24 | uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B)
}

// aciValue is the 32-bit value of a CMC that is a colour index, 0
// ByBlock, 256 ByLayer.
func aciValue(aci int16) uint32 {
	switch aci {
	case 0:
		return cmcByBlock << 24
	case 256:
		return cmcByLayer << 24
	}
	return cmcIndex<<24 | uint32(uint8(aci))
}

// dimstyleCMC says that the three colours of a DIMSTYLE are CMC. §20.4.68
// p. 181 has BS, which is what CMC is up to R2000; the header has the same
// variables as CMC (§9 p. 77).
const dimstyleCMC = true

// pageMapListsItself puts the section page map in its own list. §4.4 pp.
// 26-27 has one entry "for each section page in the file", and also says
// that all but the section map are data pages.
const pageMapListsItself = true

// systemPageGap is the count of page numbers left out between the data
// pages and the two system pages (§4.4 p. 27, "with a gap of 1").
const systemPageGap = 1

// containerUnknown is the field at 0x10 of a section description (§4.5
// p. 28, "Unknown (long)").
const containerUnknown = 1

// classDwgVersion is the "Dwg Version" of a class record (§10.2 p. 85).
const classDwgVersion = 0

// appString encodes a string of the summary information (§13 p. 88): "a
// 16-bit length, followed by the character bytes (0-terminated)", taking
// "2+n" bytes. Read as: n counts the zero.
func appString(s string) []byte {
	n := len(s) + 1
	return append(append([]byte{byte(n), byte(n >> 8)}, s...), 0)
}

// lwClosed is the flag of an LWPOLYLINE that is closed, in R2000 too. The
// spec's list (§20.4.85 pp. 204-205) has none. But the spec's own example
// (pp. 205-206) has the flags 528, 16 for its bulges and 512, which is not
// in the list, and draws the outline of a shaft from (0,0) to (0,30) that is
// no outline unless it is closed.
const lwClosed = 512
