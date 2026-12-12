// Package sfnt parses TrueType and OpenType font files (.ttf, .otf and .ttc
// collections): glyph outlines from both glyf and CFF tables, character
// mapping, metrics, kerning and names. It reads everything lazily from the
// byte slice it is given and never panics on malformed input.
//
// Coordinates are in font units (see UnitsPerEm) with y pointing up, as in
// the font file. WOFF and WOFF2 must be unwrapped to plain sfnt bytes first.
//
// # Variable fonts
//
// Variable TrueType fonts are supported: Axes and NamedInstances read
// fvar, and Instance returns the font at chosen axis values (normalized
// through avar, versions 1 and 2), whose outlines have the gvar deltas
// applied (with interpolation of untouched points and the phantom
// points), whose advances have the HVAR deltas (or the phantom points'
// when there is no HVAR) and whose Metrics have the MVAR deltas. The
// results match HarfBuzz's. A Font from Parse is the default instance.
// Not covered: CFF2 outlines (Parse refuses CFF2-only fonts), variations
// of kerning and of the GDEF, GPOS, GSUB and COLR tables (font/shape and
// font/color read those), vertical metrics (VVAR) and Subset, which
// always writes the default instance.
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package sfnt

import (
	"errors"
	"fmt"
	"math"
	"sync"

	"git.radon.win/radon/radlib-go/internal/errs"
)

// GlyphID indexes a glyph in a font. Glyph 0 is .notdef.
type GlyphID uint16

// Errors returned by the parser.
var (
	ErrNotSfnt     = errors.New("sfnt: not a TrueType or OpenType font")
	ErrMissing     = errors.New("sfnt: required table missing")
	ErrMalformed   = errors.New("sfnt: malformed font")
	ErrUnsupported = errs.Unsupported("sfnt: unsupported font format")
	ErrNoGlyph     = errors.New("sfnt: glyph index out of range")
)

// data is a byte slice whose accessors return zero instead of panicking
// when an offset is out of range.
type data []byte

func (d data) u8(off int) uint8 {
	if off < 0 || off >= len(d) {
		return 0
	}
	return d[off]
}

func (d data) u16(off int) uint16 {
	if off < 0 || off > len(d)-2 {
		return 0
	}
	return uint16(d[off])<<8 | uint16(d[off+1])
}

func (d data) i16(off int) int16 { return int16(d.u16(off)) }

func (d data) u24(off int) uint32 {
	if off < 0 || off > len(d)-3 {
		return 0
	}
	return uint32(d[off])<<16 | uint32(d[off+1])<<8 | uint32(d[off+2])
}

func (d data) u32(off int) uint32 {
	if off < 0 || off > len(d)-4 {
		return 0
	}
	return uint32(d[off])<<24 | uint32(d[off+1])<<16 | uint32(d[off+2])<<8 | uint32(d[off+3])
}

// slice returns d[off:off+n], or nil if that is out of range.
func (d data) slice(off, n int) data {
	if off < 0 || n < 0 || off > len(d) || n > len(d)-off {
		return nil
	}
	return d[off : off+n]
}

// from returns d[off:], or nil if off is out of range.
func (d data) from(off int) data {
	if off < 0 || off > len(d) {
		return nil
	}
	return d[off:]
}

// tag makes a table tag from a 4-byte string.
func tag(s string) uint32 {
	return uint32(s[0])<<24 | uint32(s[1])<<16 | uint32(s[2])<<8 | uint32(s[3])
}

// Font is a parsed font. It is safe for concurrent use; methods that
// produce outlines write only into caller-provided buffers.
type Font struct {
	src    data
	tables map[uint32]data

	unitsPerEm  int
	locaLong    bool
	numGlyphs   int
	numHMetrics int
	macStyle    uint16
	bounds      [4]int16 // xMin, yMin, xMax, yMax

	hhea, hmtx, os2, post data
	cmap                  cmapTable
	glyf, loca            data
	cff                   *cffFont
	kern                  data
	gpos                  *gposKern

	vf   *varFont  // variation tables, nil for a static font
	inst *instance // nil for a Font from Parse
}

// Collection is a TrueType/OpenType collection (.ttc or .otc).
type Collection struct {
	src     data
	offsets []uint32
}

// ParseCollection parses a font collection. A single font file is
// accepted too and treated as a collection of one.
func ParseCollection(b []byte) (*Collection, error) {
	d := data(b)
	if d.u32(0) != tag("ttcf") {
		if _, err := Parse(b); err != nil {
			return nil, err
		}
		return &Collection{src: d, offsets: []uint32{0}}, nil
	}
	n := int(d.u32(8))
	if n <= 0 || n > (len(d)-12)/4 {
		return nil, ErrMalformed
	}
	c := &Collection{src: d, offsets: make([]uint32, n)}
	for i := range c.offsets {
		c.offsets[i] = d.u32(12 + 4*i)
	}
	return c, nil
}

// NumFonts returns the number of fonts in the collection.
func (c *Collection) NumFonts() int { return len(c.offsets) }

// Font parses the i-th font of the collection.
func (c *Collection) Font(i int) (*Font, error) {
	if i < 0 || i >= len(c.offsets) {
		return nil, fmt.Errorf("sfnt: collection has no font %d", i)
	}
	return parseAt(c.src, int(c.offsets[i]))
}

// Parse parses a single TrueType or OpenType font. For a collection it
// returns the first font.
func Parse(b []byte) (*Font, error) {
	d := data(b)
	if d.u32(0) == tag("ttcf") {
		c, err := ParseCollection(b)
		if err != nil {
			return nil, err
		}
		return c.Font(0)
	}
	return parseAt(d, 0)
}

func parseAt(src data, off int) (*Font, error) {
	switch v := src.u32(off); v {
	case 0x00010000, tag("true"), tag("OTTO"):
	case tag("wOFF"), tag("wOF2"):
		return nil, fmt.Errorf("%w: WOFF must be decoded to sfnt first", ErrUnsupported)
	default:
		return nil, ErrNotSfnt
	}
	n := int(src.u16(off + 4))
	if n == 0 || off+12+16*n > len(src) {
		return nil, ErrMalformed
	}
	f := &Font{src: src, tables: make(map[uint32]data, n)}
	for i := 0; i < n; i++ {
		rec := off + 12 + 16*i
		t := src.u32(rec)
		toff, tlen := int(src.u32(rec+8)), int(src.u32(rec+12))
		td := src.slice(toff, tlen)
		if td == nil {
			// Some fonts round the last table's length up; clamp it.
			td = src.from(toff)
			if td == nil {
				return nil, fmt.Errorf("%w: table %q out of range", ErrMalformed, tagString(t))
			}
		}
		f.tables[t] = td
	}
	if err := f.parseTables(); err != nil {
		return nil, err
	}
	return f, nil
}

func tagString(t uint32) string {
	return string([]byte{byte(t >> 24), byte(t >> 16), byte(t >> 8), byte(t)})
}

// usable checks that the tables Parse requires are there: head, maxp,
// hhea, and glyph outlines or bitmaps.
func (f *Font) usable() error {
	head := f.tables[tag("head")]
	if len(head) < 54 {
		return fmt.Errorf("%w: head", ErrMissing)
	}
	if upem := int(head.u16(18)); upem < 16 || upem > 16384 {
		return fmt.Errorf("%w: unitsPerEm %d", ErrMalformed, upem)
	}
	if len(f.tables[tag("maxp")]) < 6 {
		return fmt.Errorf("%w: maxp", ErrMissing)
	}
	if len(f.tables[tag("hhea")]) < 36 {
		return fmt.Errorf("%w: hhea", ErrMissing)
	}
	switch {
	case f.tables[tag("CFF ")] != nil:
	case f.tables[tag("CFF2")] != nil:
		return fmt.Errorf("%w: CFF2 outlines", ErrUnsupported)
	case f.tables[tag("glyf")] != nil && f.tables[tag("loca")] != nil:
	case !f.hasBitmaps():
		return fmt.Errorf("%w: glyf/loca or CFF", ErrMissing)
	}
	return nil
}

func (f *Font) parseTables() error {
	if err := f.usable(); err != nil {
		return err
	}
	head := f.tables[tag("head")]
	f.unitsPerEm = int(head.u16(18))
	f.bounds = [4]int16{head.i16(36), head.i16(38), head.i16(40), head.i16(42)}
	f.macStyle = head.u16(44)
	f.locaLong = head.i16(50) == 1

	maxp := f.tables[tag("maxp")]
	f.numGlyphs = int(maxp.u16(4))

	f.hhea = f.tables[tag("hhea")]
	f.hmtx = f.tables[tag("hmtx")]
	f.numHMetrics = int(f.hhea.u16(34))
	if f.numHMetrics > f.numGlyphs || 4*f.numHMetrics > len(f.hmtx) {
		f.numHMetrics = min(f.numGlyphs, len(f.hmtx)/4)
	}
	f.os2 = f.tables[tag("OS/2")]
	f.post = f.tables[tag("post")]

	if c := f.tables[tag("cmap")]; c != nil {
		f.cmap = parseCmap(c)
	}

	if cff := f.tables[tag("CFF ")]; cff != nil {
		c, err := parseCFF(cff, f.numGlyphs, f.unitsPerEm)
		if err != nil {
			return err
		}
		f.cff = c
	} else if f.tables[tag("glyf")] != nil && f.tables[tag("loca")] != nil {
		f.glyf, f.loca = f.tables[tag("glyf")], f.tables[tag("loca")]
	}
	// Otherwise the font is bitmap-only, such as Noto Color Emoji: its
	// glyphs load as empty outlines.
	f.kern = f.tables[tag("kern")]
	if g := f.tables[tag("GPOS")]; g != nil {
		f.gpos = parseGPOSKern(g)
	}
	f.vf = parseVariations(f)
	return nil
}

// UnitsPerEm returns the size of the em square in font units.
func (f *Font) UnitsPerEm() int { return f.unitsPerEm }

// NumGlyphs returns the number of glyphs.
func (f *Font) NumGlyphs() int { return f.numGlyphs }

// HasTable reports whether the font contains a table, such as "GSUB".
func (f *Font) HasTable(t string) bool {
	if len(t) != 4 {
		return false
	}
	_, ok := f.tables[tag(t)]
	return ok
}

// Table returns the raw bytes of a table, or nil. The slice aliases the
// font data.
func (f *Font) Table(t string) []byte {
	if len(t) != 4 {
		return nil
	}
	return f.tables[tag(t)]
}

// HasOutlines reports whether the font has glyph outlines (glyf or CFF).
// Bitmap-only fonts have none: every glyph loads as an empty outline, and
// the bitmaps come from font/color.
func (f *Font) HasOutlines() bool { return f.cff != nil || f.glyf != nil }

func (f *Font) hasBitmaps() bool {
	for _, t := range []string{"CBLC", "EBLC", "sbix", "bloc"} {
		if f.tables[tag(t)] != nil {
			return true
		}
	}
	return false
}

// IsCFF reports whether outlines are cubic CFF charstrings rather than
// quadratic glyf contours.
func (f *Font) IsCFF() bool { return f.cff != nil }

// Metrics are font-wide vertical metrics in font units. Descent is
// negative below the baseline.
type Metrics struct {
	Ascent, Descent, LineGap int
	CapHeight, XHeight       int // 0 when the font does not say
	// Bounds is the union of all glyph bounding boxes: xMin, yMin, xMax,
	// yMax.
	Bounds [4]int
}

// Metrics returns the font's vertical metrics. It uses the OS/2 typographic
// values when the font asks for them (USE_TYPO_METRICS), otherwise hhea.
// At an instance of a variable font the MVAR deltas for the ascender,
// descender, line gap, cap height and x-height are added, as HarfBuzz
// adds them; Bounds stays the default instance's head table box.
func (f *Font) Metrics() Metrics {
	m := Metrics{
		Ascent:  int(f.hhea.i16(4)),
		Descent: int(f.hhea.i16(6)),
		LineGap: int(f.hhea.i16(8)),
		Bounds:  [4]int{int(f.bounds[0]), int(f.bounds[1]), int(f.bounds[2]), int(f.bounds[3])},
	}
	if len(f.os2) >= 78 {
		if f.os2.u16(62)&(1<<7) != 0 { // fsSelection USE_TYPO_METRICS
			m.Ascent, m.Descent, m.LineGap = int(f.os2.i16(68)), int(f.os2.i16(70)), int(f.os2.i16(72))
		}
		if f.os2.u16(0) >= 2 && len(f.os2) >= 90 {
			m.XHeight, m.CapHeight = int(f.os2.i16(86)), int(f.os2.i16(88))
		}
	}
	if f.varied() && f.vf.mvar != nil {
		add := func(v *int, t string) {
			*v = int(math.Round(float64(*v) + float64(f.vf.mvar.delta(tag(t), f.inst.mvar))))
		}
		add(&m.Ascent, "hasc")
		add(&m.Descent, "hdsc")
		add(&m.LineGap, "hlgp")
		if m.XHeight != 0 {
			add(&m.XHeight, "xhgt")
		}
		if m.CapHeight != 0 {
			add(&m.CapHeight, "cpht")
		}
	}
	return m
}

// Style describes the font's weight and slant. ItalicAngle is the post
// table's italic angle in degrees counter-clockwise from vertical, so text
// that leans right has a negative angle.
type Style struct {
	Weight      int  // OS/2 usWeightClass, 1 to 1000 (100 thin, 400 regular, 900 black); 400 when absent or out of range
	Italic      bool // italic or oblique
	FixedPitch  bool // monospaced
	ItalicAngle float64
}

// Style returns the font's style flags. At an instance of a variable font
// (see Instance), Weight is the "wght" axis value and ItalicAngle the
// "slnt" one, when the font has those axes, as fontTools' instancer
// writes them into a static instance.
func (f *Font) Style() Style {
	s := Style{Weight: 400, Italic: f.macStyle&2 != 0}
	if len(f.os2) >= 64 {
		if w := int(f.os2.u16(4)); w >= 1 && w <= 1000 {
			s.Weight = w
		}
		s.Italic = s.Italic || f.os2.u16(62)&(1|1<<9) != 0
	}
	if len(f.post) >= 16 {
		s.ItalicAngle = float64(int32(f.post.u32(4))) / 65536
		s.FixedPitch = f.post.u32(12) != 0
	}
	if f.inst != nil {
		for i, a := range f.vf.axes {
			switch a.Tag {
			case "wght":
				s.Weight = int(math.Round(min(max(f.inst.user[i], 1), 1000)))
			case "slnt":
				s.ItalicAngle = min(max(f.inst.user[i], -90), 90)
			}
		}
	}
	return s
}

// GlyphAdvance returns the horizontal advance width and left side bearing
// of a glyph. At an instance of a variable font (see Instance) the
// advance has the HVAR delta added or, without HVAR, comes from the gvar
// phantom points, and the left side bearing is the varied outline's
// xMin unless HVAR has a left side bearing map; that costs a glyph load,
// so call AdvanceWidth when only the advance is needed.
func (f *Font) GlyphAdvance(g GlyphID) (advance, lsb int) {
	if !f.varied() || int(g) >= f.numGlyphs {
		return f.hmtxMetrics(g)
	}
	advance = f.AdvanceWidth(g)
	_, lsb = f.hmtxMetrics(g)
	if h := f.vf.hvar; h != nil && h.lsbMap != nil {
		o, i := h.lsbMap.lookup(int(g))
		return advance, lsb + int(math.Round(float64(h.store.delta(o, i, f.inst.hvar))))
	}
	if f.glyf == nil || f.vf.gvar == nil {
		return advance, lsb
	}
	o := outlinePool.Get().(*Outline)
	defer outlinePool.Put(o)
	if err := f.LoadGlyph(g, o); err == nil && len(o.Segments) > 0 {
		xMin, _, _, _ := o.Bounds()
		lsb = int(math.Round(float64(xMin)))
	}
	return advance, lsb
}

var outlinePool = sync.Pool{New: func() any { return new(Outline) }}

// AdvanceWidth returns the horizontal advance width of a glyph, the first
// result of GlyphAdvance, without the cost of a left side bearing that
// GlyphAdvance has at some instances of variable fonts.
func (f *Font) AdvanceWidth(g GlyphID) int {
	adv, _ := f.hmtxMetrics(g)
	if !f.varied() || int(g) >= f.numGlyphs {
		return adv
	}
	if h := f.vf.hvar; h != nil {
		o, i := h.advMap.lookup(int(g))
		return max(0, adv+int(math.Round(float64(h.store.delta(o, i, f.inst.hvar)))))
	}
	if f.glyf == nil || f.vf.gvar == nil {
		return adv
	}
	// No HVAR: the advance is the distance between the varied phantom
	// points, as HarfBuzz takes it.
	o := outlinePool.Get().(*Outline)
	defer outlinePool.Put(o)
	ph, err := f.loadGlyf(g, o)
	if err != nil {
		return adv
	}
	return max(0, int(math.Round(float64(ph[1]-ph[0]))))
}

// hmtxMetrics returns the default instance's advance and left side
// bearing from hmtx.
func (f *Font) hmtxMetrics(g GlyphID) (advance, lsb int) {
	i := int(g)
	if i >= f.numGlyphs || f.numHMetrics == 0 {
		return 0, 0
	}
	if i < f.numHMetrics {
		return int(f.hmtx.u16(4 * i)), int(f.hmtx.i16(4*i + 2))
	}
	adv := int(f.hmtx.u16(4 * (f.numHMetrics - 1)))
	return adv, int(f.hmtx.i16(4*f.numHMetrics + 2*(i-f.numHMetrics)))
}

// GlyphIndex returns the glyph for a character, or 0 if the font lacks it.
// A cmap entry naming a glyph past NumGlyphs counts as lacking it, as in
// FreeType: such a glyph has no outline or advance, and 0 lets callers
// fall back to another font instead of drawing nothing.
func (f *Font) GlyphIndex(r rune) GlyphID {
	g := f.cmap.lookup(r)
	if int(g) >= f.numGlyphs {
		return 0
	}
	return g
}

// Kern returns the horizontal kerning adjustment between two glyphs in
// font units, from GPOS pair positioning or, failing that, the kern table.
// A GPOS 'kern' lookup whose pair tables run past their subtable counts as
// no GPOS kerning, as HarfBuzz drops such a GPOS table.
func (f *Font) Kern(a, b GlyphID) int {
	if f.gpos != nil && f.gpos.ok {
		return f.gpos.kern(a, b)
	}
	return kernTable(f.kern, a, b)
}
