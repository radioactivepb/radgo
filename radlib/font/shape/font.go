package shape

import (
	"math"
	"sync"

	"git.radon.win/radon/radgo/radlib/font/color"
	"git.radon.win/radon/radgo/radlib/font/internal/varstore"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// Direction is a text direction.
type Direction uint8

// Directions. The zero value means "pick from the script".
const (
	LTR Direction = 4 + iota // left to right
	RTL                      // right to left
	TTB                      // top to bottom
	BTT                      // bottom to top
)

func (d Direction) valid() bool { return d >= LTR && d <= BTT }

// IsHorizontal reports whether d is LTR or RTL.
func (d Direction) IsHorizontal() bool { return d == LTR || d == RTL }

// IsVertical reports whether d is TTB or BTT.
func (d Direction) IsVertical() bool { return d == TTB || d == BTT }

// IsForward reports whether d is LTR or TTB.
func (d Direction) IsForward() bool { return d == LTR || d == TTB }

// IsBackward reports whether d is RTL or BTT.
func (d Direction) IsBackward() bool { return d == RTL || d == BTT }

// Reverse returns the opposite direction.
func (d Direction) Reverse() Direction {
	if !d.valid() {
		return d
	}
	return d ^ 1
}

// String returns the Direction as readable text.
func (d Direction) String() string {
	switch d {
	case LTR:
		return "ltr"
	case RTL:
		return "rtl"
	case TTB:
		return "ttb"
	case BTT:
		return "btt"
	}
	return "invalid"
}

// Font is a font prepared for shaping. It caches the parsed layout
// tables and shaping plans and is safe for concurrent use.
type Font struct {
	sf   *sfnt.Font
	upem int32

	gsub, gpos *layoutTable
	gdef       *gdefTable
	morx       *morxTable // nil for a font with GSUB
	kern       data
	cmap14     data
	vmtx       data
	numVMetric int
	vorg       data
	hasGlyf    bool
	outlines   bool        // glyf, CFF or CFF2 present
	bitmaps    *color.Font // set when the font has sbix or CBDT bitmaps
	glyf, loca data
	locaLong   bool
	ascender   int32
	descender  int32

	// Variations, set when sf is a non-default instance of a variable
	// font (sfnt.Font.Instance): the normalized coordinates and GDEF's
	// item variation store at them (nil without one). varied is
	// HarfBuzz's has_nonzero_coords.
	varied bool
	coords []int16
	vars   *varstore.Instance

	mu       sync.Mutex
	plans    map[string]*plan
	planSize int // the sizes of plans added up (plan.size)

	cmapCache    dmCache
	extentsCache glyphCache[glyphExtents] // where extents load outlines
	advanceCache glyphCache[int32]        // at instances of TrueType fonts
}

// NewFont prepares f for shaping. For an instance of a variable font
// (sfnt.Font.Instance), shaping applies that instance's variations; see
// "Variable fonts" in the package documentation.
func NewFont(f *sfnt.Font) *Font {
	sf := &Font{sf: f, upem: int32(f.UnitsPerEm()), plans: map[string]*plan{}}
	sf.gdef = parseGDEF(data(f.Table("GDEF")))
	sf.gsub = parseLayout(data(f.Table("GSUB")), false)
	sf.gpos = parseLayout(data(f.Table("GPOS")), true)
	if sf.gsub == nil {
		sf.morx = parseMorx(data(f.Table("morx")), data(f.Table("feat")))
	}
	if nc := f.NormalizedCoords(); nc != nil {
		sf.coords = make([]int16, len(nc))
		for i, c := range nc {
			// Exact: NormalizedCoords returns multiples of 1/16384.
			sf.coords[i] = int16(math.Round(c * 16384))
			sf.varied = sf.varied || sf.coords[i] != 0
		}
		if sf.varied {
			sf.vars = varstore.NewInstance(sf.gdef.store, sf.coords)
		}
	}
	sf.gsub.selectVariations(sf)
	sf.gpos.selectVariations(sf)
	sf.kern = data(f.Table("kern"))
	sf.cmap14 = findCmap14(data(f.Table("cmap")))
	if vhea := data(f.Table("vhea")); len(vhea) >= 36 {
		sf.vmtx = data(f.Table("vmtx"))
		sf.numVMetric = int(vhea.u16(34))
		if sf.vmtx == nil {
			sf.numVMetric = 0
		}
	}
	if v := data(f.Table("VORG")); len(v) >= 8 && v.u16(0) == 1 {
		sf.vorg = v
	}
	sf.hasGlyf = f.HasTable("glyf")
	sf.outlines = sf.hasGlyf || f.HasTable("CFF ") || f.HasTable("CFF2")
	if f.HasTable("sbix") || f.HasTable("CBDT") {
		if c := color.New(f); c.HasBitmaps() {
			sf.bitmaps = c
		}
	}
	if sf.hasGlyf {
		sf.glyf, sf.loca = data(f.Table("glyf")), data(f.Table("loca"))
		sf.locaLong = data(f.Table("head")).u16(50) != 0
	}
	m := f.Metrics()
	sf.ascender, sf.descender = int32(m.Ascent), int32(m.Descent)
	if sf.ascender == 0 && sf.descender == 0 {
		sf.ascender = sf.upem * 8 / 10
		sf.descender = sf.ascender - sf.upem
	}
	return sf
}

// SFNT returns the underlying font.
func (f *Font) SFNT() *sfnt.Font { return f.sf }

func (f *Font) numGlyphs() int { return f.sf.NumGlyphs() }

// nominalGlyph maps a character to a glyph.
func (f *Font) nominalGlyph(r rune) (uint32, bool) {
	if r < 0 {
		return 0, false
	}
	if g, ok := f.cmapCache.get(uint32(r)); ok {
		return g, g != 0
	}
	g := uint32(f.sf.GlyphIndex(r))
	f.cmapCache.set(uint32(r), g)
	return g, g != 0
}

func (f *Font) hasGlyph(r rune) bool {
	_, ok := f.nominalGlyph(r)
	return ok
}

// variationGlyph maps a character plus variation selector to a glyph,
// using cmap format 14.
// clampCount returns a record count read from a table, at most the number
// of size-byte records that fit in avail bytes, so that record offsets
// stay within the table (and within int on 32-bit platforms).
func clampCount(n uint32, avail, size int) int {
	if avail < size {
		return 0
	}
	return int(min(int64(n), int64(avail/size)))
}

func (f *Font) variationGlyph(r, vs rune) (uint32, bool) {
	t := f.cmap14
	if t == nil {
		return 0, false
	}
	n := clampCount(t.u32(6), len(t)-10, 11)
	lo, hi := 0, n
	rec := -1
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		v := rune(t.u24(10 + 11*m))
		switch {
		case vs < v:
			hi = m
		case vs > v:
			lo = m + 1
		default:
			rec = 10 + 11*m
			lo = hi
		}
	}
	if rec < 0 {
		return 0, false
	}
	if off := int(t.u32(rec + 7)); off != 0 { // non-default UVS
		nd := t.from(off)
		cnt := clampCount(nd.u32(0), len(nd)-4, 5)
		lo, hi := 0, cnt
		for lo < hi {
			m := int(uint(lo+hi) >> 1)
			v := rune(nd.u24(4 + 5*m))
			switch {
			case r < v:
				hi = m
			case r > v:
				lo = m + 1
			default:
				// As for the cmap (sfnt.Font.GlyphIndex), a glyph past
				// the end of the font is no glyph.
				g := uint32(nd.u16(4 + 5*m + 3))
				return g, int(g) < f.numGlyphs()
			}
		}
	}
	if off := int(t.u32(rec + 3)); off != 0 { // default UVS
		d := t.from(off)
		cnt := clampCount(d.u32(0), len(d)-4, 4)
		lo, hi := 0, cnt
		for lo < hi {
			m := int(uint(lo+hi) >> 1)
			start := rune(d.u24(4 + 4*m))
			end := start + rune(d.u8(4+4*m+3))
			switch {
			case r < start:
				hi = m
			case r > end:
				lo = m + 1
			default:
				return f.nominalGlyph(r)
			}
		}
	}
	return 0, false
}

func findCmap14(c data) data {
	n := int(c.u16(2))
	for i := 0; i < n; i++ {
		if c.u16(4+8*i) == 0 && c.u16(6+8*i) == 5 {
			if st := c.from(int(c.u32(8 + 8*i))); st.u16(0) == 14 {
				return st
			}
		}
	}
	return nil
}

// hAdvance is the horizontal advance, varied at an instance (HVAR, or
// the gvar phantom points).
func (f *Font) hAdvance(g uint32) int32 {
	// Without HVAR a TrueType instance takes the advance from the varied
	// glyph.
	if f.varied && f.hasGlyf {
		return f.keptAdvance(g)
	}
	return int32(f.sf.AdvanceWidth(sfnt.GlyphID(g)))
}

// keptAdvance is hAdvance, kept for the glyphs the font has.
func (f *Font) keptAdvance(g uint32) int32 {
	if int(g) >= f.numGlyphs() {
		return int32(f.sf.AdvanceWidth(sfnt.GlyphID(g)))
	}
	if a := f.advanceCache.get(uint16(g)); a != nil {
		return *a
	}
	a := int32(f.sf.AdvanceWidth(sfnt.GlyphID(g)))
	f.advanceCache.set(uint16(g), &a)
	return a
}

// varDelta returns the delta of a VariationIndex device table's item,
// in font units, unrounded; 0 at the default instance.
func (f *Font) varDelta(idx uint32) float32 {
	if !f.varied {
		return 0
	}
	return f.vars.DeltaIndex(idx)
}

// vAdvance is the vertical advance; negative, as y grows upward.
func (f *Font) vAdvance(g uint32) int32 {
	if f.numVMetric == 0 {
		return satSub(f.descender, f.ascender)
	}
	i := min(int(g), f.numVMetric-1)
	if int(g) >= f.numGlyphs() {
		return 0
	}
	return -int32(f.vmtx.u16(4 * i))
}

// tsb is the top side bearing from vmtx.
func (f *Font) tsb(g uint32) int32 {
	if int(g) < f.numVMetric {
		return int32(f.vmtx.i16(4*int(g) + 2))
	}
	return int32(f.vmtx.i16(4*f.numVMetric + 2*(int(g)-f.numVMetric)))
}

// vOrigin returns the vertical origin of a glyph, relative to its
// horizontal origin.
func (f *Font) vOrigin(g uint32) (x, y int32) {
	x = f.hAdvance(g) / 2
	if f.vorg != nil {
		n := int(f.vorg.u16(6))
		lo, hi := 0, n
		for lo < hi {
			m := int(uint(lo+hi) >> 1)
			v := uint32(f.vorg.u16(8 + 4*m))
			switch {
			case g < v:
				hi = m
			case g > v:
				lo = m + 1
			default:
				return x, int32(f.vorg.i16(8 + 4*m + 2))
			}
		}
		return x, int32(f.vorg.i16(4))
	}
	if f.numVMetric > 0 && f.hasGlyf {
		if ext, ok := f.extents(g); ok {
			return x, f.tsb(g) + ext.yBearing
		}
		return x, f.tsb(g)
	}
	fontAdvance := satSub(f.ascender, f.descender)
	if ext, ok := f.extents(g); ok {
		return x, clamp32(int64(ext.yBearing) + (int64(fontAdvance)+int64(ext.height))>>1)
	}
	return x, f.ascender
}

type extents struct {
	xBearing, yBearing, width, height int32
}

// glyphExtents is a cached result of extents.
type glyphExtents struct {
	ext extents
	ok  bool
}

// extents returns a glyph's ink box: yBearing is the top, height is
// negative.
func (f *Font) extents(g uint32) (extents, bool) {
	if int(g) >= f.numGlyphs() {
		return extents{}, false
	}
	// A TrueType glyph header gives the box at once; the rest costs.
	if f.bitmaps == nil && f.glyf != nil && !f.varied {
		return f.readExtents(g)
	}
	if e := f.extentsCache.get(uint16(g)); e != nil {
		return e.ext, e.ok
	}
	e, ok := f.readExtents(g)
	f.extentsCache.set(uint16(g), &glyphExtents{e, ok})
	return e, ok
}

// readExtents reads the ink box of glyph g, which the font has.
func (f *Font) readExtents(g uint32) (extents, bool) {
	if f.bitmaps != nil {
		// hb_ot_get_glyph_extents asks sbix and CBDT (largest strike,
		// as with no ppem set) before COLR and the outlines (#353).
		if e, ok := f.bitmaps.Extents(sfnt.GlyphID(g), nil); ok {
			return extents{xBearing: e.XBearing, yBearing: e.YBearing, width: e.Width, height: e.Height}, true
		}
	}
	if f.glyf != nil && f.varied {
		// At an instance HarfBuzz takes the box of the varied points,
		// each side rounded.
		var o sfnt.Outline
		if err := f.sf.LoadGlyph(sfnt.GlyphID(g), &o); err != nil {
			return extents{}, false
		}
		if len(o.Segments) == 0 {
			return extents{}, true
		}
		x0, y0, x1, y1 := o.Bounds()
		xmin, ymin := roundf(float64(x0)), roundf(float64(y0))
		xmax, ymax := roundf(float64(x1)), roundf(float64(y1))
		return extents{xBearing: xmin, yBearing: ymax, width: satSub(xmax, xmin), height: satSub(ymin, ymax)}, true
	}
	if f.glyf != nil {
		// TrueType: the glyph header's box, as HarfBuzz uses.
		var start, end int
		if f.locaLong {
			start, end = int(f.loca.u32(4*int(g))), int(f.loca.u32(4*int(g)+4))
		} else {
			start, end = 2*int(f.loca.u16(2*int(g))), 2*int(f.loca.u16(2*int(g)+2))
		}
		if start < 0 || end <= start || end > len(f.glyf) {
			return extents{}, true
		}
		h := f.glyf[start:end]
		x0, y0, x1, y1 := int32(h.i16(2)), int32(h.i16(4)), int32(h.i16(6)), int32(h.i16(8))
		return extents{xBearing: min(x0, x1), yBearing: max(y0, y1), width: max(x0, x1) - min(x0, x1), height: min(y0, y1) - max(y0, y1)}, true
	}
	if !f.outlines {
		// No outline table: HarfBuzz has no extents for the glyph.
		return extents{}, false
	}
	var o sfnt.Outline
	if err := f.sf.LoadGlyph(sfnt.GlyphID(g), &o); err != nil {
		return extents{}, false
	}
	if len(o.Segments) == 0 {
		return extents{}, true
	}
	x0, y0, x1, y1 := o.Bounds()
	xmin := int32(math.Floor(float64(x0)))
	ymin := int32(math.Floor(float64(y0)))
	xmax := int32(math.Ceil(float64(x1)))
	ymax := int32(math.Ceil(float64(y1)))
	return extents{xBearing: xmin, yBearing: ymax, width: xmax - xmin, height: ymin - ymax}, true
}

func clamp32(v int64) int32 {
	if v > math.MaxInt32 {
		return math.MaxInt32
	}
	if v < math.MinInt32 {
		return math.MinInt32
	}
	return int32(v)
}
