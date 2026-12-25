// Package color reads the colour glyph tables of OpenType fonts: COLR
// (versions 0 and 1) with its CPAL palettes, CBDT/CBLC colour bitmaps and
// Apple's sbix bitmaps.
//
// The package is named after the font feature; import it under another
// name, such as fontcolor, next to image/color.
//
// [Font.Paint] walks a glyph's colour description and reports it to a
// [Painter] as a sequence of transforms, clips, fills, gradients, groups
// and images, the same calls in the same order as HarfBuzz's hb-paint API
// (hb_font_paint_glyph). A renderer implements Painter once and draws
// every kind of colour glyph with it. Outlines are not drawn here: the
// painter receives glyph IDs and loads their outlines with font/sfnt.
//
// The COLR, CPAL, CBDT and sbix code is a port of HarfBuzz (MIT licence;
// Copyright © 2018 Ebrahim Byagowi, © 2020 Google, Inc., © 2022 Matthias
// Clasen and the other HarfBuzz authors).
//
// # Variable fonts
//
// New(sf.Instance(...)) paints that instance of a variable font: the
// PaintVar* formats, VarColorStop and variable clip boxes (ClipBox format
// 2) take their deltas from COLR's item variation store, through its
// DeltaSetIndexMap, as HarfBuzz does, and PaintGlyph outlines and the
// extents of painted areas come from the instance's varied outlines.
// [Font.ClipBox] returns a glyph's clip box at that instance. Results
// match HarfBuzz's. A Font from New(sf) with sf from sfnt.Parse
// is the default instance.
//
// All tables come from untrusted files. Reads are bounds checked, the
// paint graph is walked with HarfBuzz's limits on depth, edges, cycles and
// total work, and nothing in this package panics on malformed data.
//
// # Quick start
//
//	f, err := sfnt.Parse(data)
//	if err != nil {
//		return err
//	}
//	cf := color.New(f)
//	cf.Paint(glyph, painter, nil) // painter implements color.Painter
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"), except for what a symbol's documentation
// marks experimental.
package color

import (
	stdcolor "image/color"
	"math"
	"sync"
	"sync/atomic"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// Font holds the colour tables of one font. It is safe for concurrent
// use.
type Font struct {
	sf   *sfnt.Font
	upem int

	colr colrTable
	cpal cpalTable
	cblc data
	cbdt data
	sbix sbixTable

	// Caches for Extents (#182): COLR extents of glyphs without a clip
	// box, and the point bounds of the outlines they clip to. Both are
	// keyed by glyph ID, so they hold at most 65536 entries each.
	extMu      sync.Mutex
	extents    map[uint32]colrExtents
	outlines   map[sfnt.GlyphID]outlineBounds
	segsWalked atomic.Int64 // outline segments read by Extents; test hook
}

// New reads the colour tables of f. Missing or malformed tables are
// treated as absent. For an instance of a variable font
// (sfnt.Font.Instance), COLR paints are drawn at that instance.
func New(f *sfnt.Font) *Font {
	c := &Font{sf: f, upem: f.UnitsPerEm()}
	c.cpal = parseCPAL(f.Table("CPAL"))
	c.colr = parseCOLR(f.Table("COLR"))
	if nc := f.NormalizedCoords(); nc != nil {
		coords := make([]int16, len(nc))
		for i, x := range nc {
			coords[i] = int16(math.Round(x * 16384)) // exact: multiples of 1/16384
		}
		c.colr.setCoords(coords)
	}
	if cbdt := data(f.Table("CBDT")); len(cbdt) >= 4 && (cbdt.u16(0) == 2 || cbdt.u16(0) == 3) {
		c.cbdt = cbdt
		c.cblc = data(f.Table("CBLC"))
	}
	c.sbix = parseSbix(f.Table("sbix"), f.NumGlyphs())
	return c
}

// HasCOLR reports whether the font has COLR colour glyphs, and of which
// version (0 or 1; 1 also covers version-0 glyphs).
func (f *Font) HasCOLR() (version int, ok bool) {
	if !f.colr.hasData() {
		return 0, false
	}
	return int(f.colr.version), true
}

// HasBitmaps reports whether the font has PNG colour bitmaps in CBDT or
// sbix.
func (f *Font) HasBitmaps() bool { return f.cbdt != nil || f.sbix.hasData() }

// IsColorGlyph reports whether glyph g has a colour description that
// [Font.Paint] draws.
func (f *Font) IsColorGlyph(g sfnt.GlyphID) bool {
	if f.colr.hasData() {
		if f.colr.version >= 1 && f.colr.basePaint(uint32(g)) != nil {
			return true
		}
		if _, ok := f.colr.baseGlyphRecord(uint32(g)); ok {
			return true
		}
	}
	if f.sbix.hasData() {
		if _, ok := f.sbixPNG(uint32(g), 0); ok {
			return true
		}
	}
	if f.cbdt != nil {
		if _, ok := f.cbdtPNG(uint32(g), 0); ok {
			return true
		}
	}
	return false
}

// Palettes.

// NumPalettes returns the number of CPAL palettes.
func (f *Font) NumPalettes() int { return int(f.cpal.numPalettes) }

// NumPaletteEntries returns the number of colours in each palette.
func (f *Font) NumPaletteEntries() int { return int(f.cpal.numColors) }

// Palette returns the colours of palette i, not premultiplied, or nil if
// there is no such palette.
func (f *Font) Palette(i int) []stdcolor.NRGBA {
	colors := f.cpal.paletteColors(i)
	if colors == nil {
		return nil
	}
	out := make([]stdcolor.NRGBA, len(colors)/4)
	for j := range out {
		out[j] = bgra(colors.u32(4 * j))
	}
	return out
}

// PaletteFlags describe what a palette is meant for.
type PaletteFlags uint32

const (
	// UsableWithLightBackground marks a palette for light backgrounds.
	UsableWithLightBackground PaletteFlags = 1 << 0
	// UsableWithDarkBackground marks a palette for dark backgrounds.
	UsableWithDarkBackground PaletteFlags = 1 << 1
)

// PaletteFlags returns the flags of palette i (CPAL version 1).
func (f *Font) PaletteFlags(i int) PaletteFlags { return f.cpal.paletteFlags(i) }

// PaletteName returns the name ID of palette i's label, or 0xFFFF.
// Look the name up with [sfnt.Font.Name].
func (f *Font) PaletteName(i int) sfnt.NameID { return f.cpal.paletteName(i) }

// PaletteEntryName returns the name ID of the label for colour index i in
// every palette, or 0xFFFF.
func (f *Font) PaletteEntryName(i int) sfnt.NameID { return f.cpal.entryName(i) }

// COLR version 0.

// Layer is one layer of a COLR version 0 glyph: an outline glyph filled
// with a palette colour.
type Layer struct {
	Glyph sfnt.GlyphID
	// PaletteIndex selects the colour; 0xFFFF means the text colour.
	PaletteIndex uint16
}

// Layers returns the layers of a COLR version 0 glyph, bottom first, or
// nil.
func (f *Font) Layers(g sfnt.GlyphID) []Layer {
	rec, ok := f.colr.baseGlyphRecord(uint32(g))
	if !ok {
		return nil
	}
	layers := f.colr.layers(rec)
	out := make([]Layer, len(layers)/4)
	for i := range out {
		out[i] = Layer{sfnt.GlyphID(layers.u16(4 * i)), layers.u16(4*i + 2)}
	}
	return out
}

func bgra(v uint32) stdcolor.NRGBA {
	return stdcolor.NRGBA{R: uint8(v >> 8), G: uint8(v >> 16), B: uint8(v >> 24), A: uint8(v)}
}

// CPAL.

type cpalTable struct {
	d                         data
	version                   uint16
	numColors, numPalettes    uint16
	numColorRecords           uint16
	records                   data
	flags, labels, entryNames data
}

func parseCPAL(b []byte) cpalTable {
	d := data(b)
	if len(d) < 12 {
		return cpalTable{}
	}
	t := cpalTable{d: d, version: d.u16(0), numColors: d.u16(2), numPalettes: d.u16(4), numColorRecords: d.u16(6)}
	// Added in uint64: int(uint32) is negative on 32-bit platforms.
	off := d.u32(8)
	if uint64(off)+4*uint64(t.numColorRecords) > uint64(len(d)) || 12+2*int(t.numPalettes) > len(d) {
		return cpalTable{} // HarfBuzz's sanitizer rejects the table
	}
	t.records = d[off : int(off)+4*int(t.numColorRecords)]
	if t.version >= 1 {
		v1 := 12 + 2*int(t.numPalettes)
		if v1+12 > len(d) {
			return cpalTable{}
		}
		t.flags = arrayAt(d, d.u32(v1), 4*int(t.numPalettes))
		t.labels = arrayAt(d, d.u32(v1+4), 2*int(t.numPalettes))
		t.entryNames = arrayAt(d, d.u32(v1+8), 2*int(t.numColors))
	}
	return t
}

// arrayAt returns n bytes at offset off of d, or nil for a null or
// out-of-range offset.
func arrayAt(d data, off uint32, n int) data {
	if off == 0 || uint64(off)+uint64(n) > uint64(len(d)) {
		return nil
	}
	return d[off : int(off)+n]
}

// paletteColors returns palette i's BGRA records. HarfBuzz clips the
// palette to the records that exist.
func (t *cpalTable) paletteColors(i int) data {
	if i < 0 || i >= int(t.numPalettes) {
		return nil
	}
	start := int(t.d.u16(12 + 2*i))
	n := len(t.records) / 4
	if start > n {
		return data{}
	}
	end := min(start+int(t.numColors), n)
	return t.records[4*start : 4*end]
}

func (t *cpalTable) paletteFlags(i int) PaletteFlags {
	if t.flags == nil || i < 0 || i >= int(t.numPalettes) {
		return 0
	}
	return PaletteFlags(t.flags.u32(4 * i))
}

func (t *cpalTable) paletteName(i int) sfnt.NameID {
	if t.labels == nil || i < 0 || i >= int(t.numPalettes) {
		return 0xFFFF
	}
	return sfnt.NameID(t.labels.u16(2 * i))
}

func (t *cpalTable) entryName(i int) sfnt.NameID {
	if t.entryNames == nil || i < 0 || i >= int(t.numColors) {
		return 0xFFFF
	}
	return sfnt.NameID(t.entryNames.u16(2 * i))
}
