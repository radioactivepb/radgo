package pdf

import (
	"encoding/binary"
	"slices"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// wholeTables are the tables a font embedded whole takes along: those
// registered for OpenType and TrueType fonts, without DSIG, a signature
// over the file the font came from.
var wholeTables = []string{
	"BASE", "CBDT", "CBLC", "COLR", "CPAL", "EBDT", "EBLC", "EBSC", "GDEF",
	"GPOS", "GSUB", "HVAR", "JSTF", "LTSH", "MATH", "MERG", "MVAR", "OS/2",
	"PCLT", "STAT", "SVG ", "VDMX", "VORG", "VVAR", "acnt", "ankr", "avar",
	"bdat", "bloc", "bsln", "cmap", "cvar", "cvt ", "fdsc", "feat", "fmtx",
	"fond", "fpgm", "fvar", "gasp", "gcid", "glyf", "gvar", "hdmx", "head",
	"hhea", "hmtx", "just", "kern", "kerx", "lcar", "loca", "ltag", "maxp",
	"meta", "mort", "morx", "name", "opbd", "post", "prep", "prop", "sbix",
	"trak", "vhea", "vmtx", "xref", "Zapf",
}

// maxWholeFont bounds the file of a font embedded whole. Real TrueType
// fonts, CJK and variable ones included, are well below it; it is there
// because a file's directory can name the same bytes many times over.
const maxWholeFont = 128 << 20

// wholeSize returns the size of the file wholeFont makes of sf.
func wholeSize(sf *sfnt.Font) int64 {
	size := int64(12)
	for _, t := range wholeTables {
		if sf.HasTable(t) {
			size += 16 + (int64(len(sf.Table(t)))+3)&^3
		}
	}
	return size
}

// wholeFont returns sf as a TrueType font file of its own, with all its
// glyphs and its tables unchanged; sf may be one font of a collection.
func wholeFont(sf *sfnt.Font) []byte {
	var tags []string
	for _, t := range wholeTables {
		if sf.HasTable(t) {
			tags = append(tags, t)
		}
	}
	slices.Sort(tags)
	be := binary.BigEndian
	n := len(tags)
	sr, sel := 1, 0
	for sr*2 <= n {
		sr *= 2
		sel++
	}
	out := make([]byte, 12+16*n)
	be.PutUint32(out, 0x00010000)
	be.PutUint16(out[4:], uint16(n))
	be.PutUint16(out[6:], uint16(16*sr))
	be.PutUint16(out[8:], uint16(sel))
	be.PutUint16(out[10:], uint16(16*(n-sr)))
	sum := func(b []byte) (s uint32) { // len(b) a multiple of 4
		for p := 0; p < len(b); p += 4 {
			s += be.Uint32(b[p:])
		}
		return s
	}
	head := 0
	for i, t := range tags {
		b := sf.Table(t)
		off := len(out)
		out = append(out, b...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
		if t == "head" && len(b) >= 12 {
			head = off
			be.PutUint32(out[off+8:], 0) // checkSumAdjustment, set below
		}
		rec := out[12+16*i:]
		copy(rec, t)
		be.PutUint32(rec[4:], sum(out[off:]))
		be.PutUint32(rec[8:], uint32(off))
		be.PutUint32(rec[12:], uint32(len(b)))
	}
	if head > 0 {
		be.PutUint32(out[head+8:], 0xB1B0AFBA-sum(out))
	}
	return out
}
