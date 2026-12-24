package pdfcanvas

import (
	"encoding/binary"
	"sort"
	"sync"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// blankUnitsPerEm is the em of the blank font, in font units, and
// blankMaxAdvance its widest glyph.
const (
	blankUnitsPerEm = 1000
	blankMaxAdvance = 16 * blankUnitsPerEm
)

// blankSfnt returns a TrueType font of empty glyphs, made here rather
// than read from a file: glyph n is n font units wide, up to
// blankMaxAdvance. Glyphs whose font doc/pdf does not embed are drawn as
// paths, and their text is written over them with the blank glyph as wide
// as the real one: invisible, but there for copy, search and screen
// readers (#320). The widths matter: viewers find words and columns from
// them, and break Latin text apart if every glyph is an em wide (#293).
// doc/pdf gives a glyph drawn with different texts a code for each, so
// these carry any text.
var blankSfnt = sync.OnceValues(func() (*sfnt.Font, error) {
	return sfnt.Parse(blankFontData())
})

func blankFontData() []byte {
	const numGlyphs = blankMaxAdvance + 1
	be := binary.BigEndian
	head := make([]byte, 54)
	be.PutUint32(head[0:], 0x00010000) // version
	be.PutUint32(head[4:], 0x00010000) // fontRevision
	be.PutUint32(head[12:], 0x5F0F3CF5)
	be.PutUint16(head[18:], blankUnitsPerEm)
	// Bounding box 0, -120, 1000, 880: the em square of a CJK font.
	be.PutUint16(head[38:], uint16(0xFFFF-120+1))
	be.PutUint16(head[40:], blankUnitsPerEm)
	be.PutUint16(head[42:], 880)
	be.PutUint16(head[48:], 2) // fontDirectionHint
	be.PutUint16(head[50:], 1) // indexToLocFormat: long

	hhea := make([]byte, 36)
	be.PutUint32(hhea[0:], 0x00010000)
	be.PutUint16(hhea[4:], 880)                  // ascender
	be.PutUint16(hhea[6:], uint16(0xFFFF-120+1)) // descender
	be.PutUint16(hhea[10:], blankMaxAdvance)     // advanceWidthMax
	be.PutUint16(hhea[18:], 1)                   // caretSlopeRise
	be.PutUint16(hhea[34:], numGlyphs)           // numberOfHMetrics

	maxp := make([]byte, 32)
	be.PutUint32(maxp[0:], 0x00010000)
	be.PutUint16(maxp[4:], numGlyphs)
	be.PutUint16(maxp[14:], 1) // maxZones

	hmtx := make([]byte, 4*numGlyphs) // advance, left side bearing 0
	for i := range numGlyphs {
		be.PutUint16(hmtx[4*i:], uint16(i))
	}
	loca := make([]byte, 4*(numGlyphs+1)) // every glyph is empty: all 0
	post := make([]byte, 32)
	be.PutUint32(post[0:], 0x00030000) // no glyph names

	// name: the PostScript name (ID 6), in UTF-16BE for Windows.
	const psName = "RadUIText"
	name := make([]byte, 18, 18+2*len(psName))
	be.PutUint16(name[2:], 1)  // count
	be.PutUint16(name[4:], 18) // string storage offset
	be.PutUint16(name[6:], 3)  // platform Windows
	be.PutUint16(name[8:], 1)  // Unicode BMP
	be.PutUint16(name[10:], 0x409)
	be.PutUint16(name[12:], 6)
	be.PutUint16(name[14:], uint16(2*len(psName)))
	for _, r := range psName {
		name = be.AppendUint16(name, uint16(r))
	}

	return sfntFile(map[string][]byte{
		"head": head, "hhea": hhea, "maxp": maxp, "hmtx": hmtx,
		"loca": loca, "glyf": {}, "post": post, "name": name,
	})
}

// sfntFile lays out an sfnt file of tables, with the directory sorted
// by tag, each table on a 4-byte boundary, and checksums.
func sfntFile(tables map[string][]byte) []byte {
	be := binary.BigEndian
	tags := make([]string, 0, len(tables))
	for t := range tables {
		tags = append(tags, t)
	}
	sort.Strings(tags)
	n := len(tags)
	sr, sel := 1, 0
	for sr*2 <= n {
		sr *= 2
		sel++
	}
	out := make([]byte, 12+16*n)
	be.PutUint32(out[0:], 0x00010000)
	be.PutUint16(out[4:], uint16(n))
	be.PutUint16(out[6:], uint16(16*sr))
	be.PutUint16(out[8:], uint16(sel))
	be.PutUint16(out[10:], uint16(16*(n-sr)))
	for i, t := range tags {
		b := tables[t]
		off := len(out)
		out = append(out, b...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
		var sum uint32
		for p := off; p < len(out); p += 4 {
			sum += be.Uint32(out[p:])
		}
		rec := out[12+16*i:]
		copy(rec, t)
		be.PutUint32(rec[4:], sum)
		be.PutUint32(rec[8:], uint32(off))
		be.PutUint32(rec[12:], uint32(len(b)))
	}
	return out
}
