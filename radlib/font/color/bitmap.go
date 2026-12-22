package color

import (
	"math"
	"sort"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// Bitmap glyphs: CBDT/CBLC and sbix, as HarfBuzz paints them (PNG only).

// maxCBLCStrikes bounds the strikes looked at (HB_CBLC_MAX_STRIKES).
const maxCBLCStrikes = 256

// pngGlyph is a located PNG bitmap.
type pngGlyph struct {
	png    data
	ppemX  int // strike size
	ppemY  int
	x, y   int // sbix origin offset
	pixExt Extents
}

// cblcStrike chooses a CBLC BitmapSizeTable (CBLC::choose_strike).
func (f *Font) cblcStrike(ppem int) data {
	d := f.cblc
	if len(d) < 8 || (d.u16(0) != 2 && d.u16(0) != 3) {
		return nil
	}
	n := int(d.u32(4))
	if uint64(8)+48*uint64(n) > uint64(len(d)) {
		return nil
	}
	n = min(n, maxCBLCStrikes)
	if n == 0 {
		return nil
	}
	req := ppem
	if req <= 0 {
		req = 1 << 30
	}
	size := func(i int) int { return max(int(d.u8(8+48*i+44)), int(d.u8(8+48*i+45))) }
	best, bestPPEM := 0, size(0)
	for i := 1; i < n; i++ {
		p := size(i)
		if (req <= p && p < bestPPEM) || (req > bestPPEM && p > bestPPEM) {
			best, bestPPEM = i, p
		}
	}
	return d[8+48*best : 8+48*best+48]
}

// cbdtImage finds glyph g's image in the chosen strike: its offset,
// length and format in CBDT, and the index subtable (for format 19's
// metrics).
func (f *Font) cbdtImage(g uint32, ppem int) (strike, sub data, off, length int, format uint16, ok bool) {
	strike = f.cblcStrike(ppem)
	if strike == nil || strike.u8(44) == 0 || strike.u8(45) == 0 {
		return
	}
	arr := f.cblc.from(strike.u32(0))
	n := int(strike.u32(8))
	if arr == nil || uint64(8)*uint64(n) > uint64(len(arr)) {
		return
	}
	for i := 0; i < n; i++ { // IndexSubtableArray::find_table
		first, last := uint32(arr.u16(8*i)), uint32(arr.u16(8*i+2))
		if first > g || g > last {
			continue
		}
		sub = arr.from(arr.u32(8*i + 4))
		if !indexSubtableValid(sub, int(last-first+1)) {
			return
		}
		format = sub.u16(2)
		base := uint64(sub.u32(4))
		var o, l uint64
		switch sub.u16(0) {
		case 1, 3:
			w := 4
			if sub.u16(0) == 3 {
				w = 2
			}
			idx := int(g - first)
			at := func(k int) uint64 {
				if w == 4 {
					return uint64(sub.u32(8 + 4*k))
				}
				return uint64(sub.u16(8 + 2*k))
			}
			a, b := at(idx), at(idx+1)
			if b <= a {
				return
			}
			o, l = base+a, b-a
		case 2:
			size := uint64(sub.u32(8))
			if size == 0 {
				return
			}
			o, l = base+uint64(g-first)*size, size
		case 5:
			size := uint64(sub.u32(8))
			cnt := int(sub.u32(20))
			lo, hi, idx := 0, cnt, -1
			for lo < hi {
				m := int(uint(lo+hi) >> 1)
				v := uint32(sub.u16(24 + 2*m))
				switch {
				case g < v:
					hi = m
				case g > v:
					lo = m + 1
				default:
					idx, lo = m, hi
				}
			}
			if idx < 0 || size == 0 {
				return
			}
			o, l = base+uint64(idx)*size, size
		default:
			return
		}
		if o > math.MaxUint32 || l > math.MaxUint32 || o > uint64(len(f.cbdt)) || uint64(len(f.cbdt))-o < l {
			return
		}
		return strike, sub, int(o), int(l), format, true
	}
	return
}

// indexSubtableValid is the IndexSubtable sanitizer: a subtable that
// fails it is treated as null.
func indexSubtableValid(s data, count int) bool {
	if len(s) < 8 {
		return false
	}
	switch s.u16(0) {
	case 1:
		return 8+4*(count+1) <= len(s)
	case 3:
		return 8+2*(count+1) <= len(s)
	case 2:
		return len(s) >= 20
	case 5:
		return len(s) >= 24 && uint64(24)+2*uint64(s.u32(20)) <= uint64(len(s))
	}
	return true
}

// cbdtPNG locates glyph g's PNG in CBDT (CBDT::accelerator_t's
// reference_png) and its pixel extents (get_extents with scale false).
// hasExt is false when the image has no metrics, which HarfBuzz then
// does not paint: format 19 needs an index subtable of format 2 or 5.
func (f *Font) cbdtPNG(g uint32, ppem int) (pg pngGlyph, hasExt bool) {
	strike, sub, off, length, format, ok := f.cbdtImage(g, ppem)
	if !ok {
		return pngGlyph{}, false
	}
	small := func(m data) Extents {
		return Extents{XBearing: int32(int8(m.u8(2))), YBearing: int32(int8(m.u8(3))),
			Width: int32(m.u8(1)), Height: -int32(m.u8(0))}
	}
	img := f.cbdt[off:]
	var head int
	switch format {
	case 17:
		head = 9
		pg.pixExt, hasExt = small(img), true
	case 18:
		head = 12
		pg.pixExt, hasExt = small(img), true
	case 19:
		head = 4
		if f := sub.u16(0); f == 2 || f == 5 {
			pg.pixExt, hasExt = small(sub[12:]), true
		}
	default:
		return pngGlyph{}, false
	}
	if length < head {
		return pngGlyph{}, false
	}
	n := img.u32(head - 4)
	png := img[head:]
	if uint64(n) < uint64(len(png)) { // not int(n): negative on 32-bit
		png = png[:n]
	}
	pg.png, pg.ppemX, pg.ppemY = png, int(strike.u8(44)), int(strike.u8(45))
	return pg, hasExt
}

// PNG returns the PNG image of bitmap glyph g from the strike PPEM
// selects (0 for the largest), from sbix or else CBDT, as
// hb_ot_color_glyph_reference_png, or nil. When an sbix strike has no
// image for g, the next larger strike that has one is used, or else the
// next smaller. The slice aliases the font data.
func (f *Font) PNG(g sfnt.GlyphID, ppem int) []byte {
	if pg, ok := f.sbixPNG(uint32(g), ppem); ok {
		return pg.png
	}
	if pg, _ := f.cbdtPNG(uint32(g), ppem); pg.png != nil {
		return pg.png
	}
	return nil
}

// sbix.

type sbixTable struct {
	d         data
	numGlyphs int
	strikes   []data // nil for strikes the sanitizer would neuter
	ppems     []int  // distinct strike sizes, sorted
	byPPEM    map[int]int
}

func parseSbix(b []byte, numGlyphs int) sbixTable {
	d := data(b)
	if len(d) < 8 || d.u16(0) < 1 {
		return sbixTable{}
	}
	n := int(d.u32(4))
	if uint64(8)+4*uint64(n) > uint64(len(d)) {
		return sbixTable{}
	}
	t := sbixTable{d: d, numGlyphs: numGlyphs, byPPEM: map[int]int{}}
	for i := 0; i < n; i++ {
		s := d.from(d.u32(8 + 4*i))
		if len(s) < 4+4*(numGlyphs+1) {
			s = nil
		}
		t.strikes = append(t.strikes, s)
		ppem := int(s.u16(0))
		if _, ok := t.byPPEM[ppem]; !ok {
			t.byPPEM[ppem] = i
			t.ppems = append(t.ppems, ppem)
		}
	}
	sort.Ints(t.ppems)
	return t
}

func (t *sbixTable) hasData() bool { return t.d != nil }

// choose returns the index in t.ppems of the smallest strike at least
// ppem in size, or of the largest. ppems must not be empty.
func (t *sbixTable) choose(ppem int) int {
	req := ppem
	if req <= 0 {
		req = 1 << 30
	}
	return min(sort.SearchInts(t.ppems, req), len(t.ppems)-1)
}

// maxSbixTries bounds the strikes looked at for one glyph, against a font
// made of thousands of strikes; Apple Color Emoji has nine.
const maxSbixTries = 64

// sbixPNG locates glyph g's PNG in the strike ppem selects or, when that
// one has none for g, in the next larger one that does, or else the next
// smaller. HarfBuzz looks at the one strike only, but Apple Color Emoji
// of macOS 26 leaves some 150 glyphs out of its middle strikes (radgo
// #108).
func (f *Font) sbixPNG(g uint32, ppem int) (pngGlyph, bool) {
	t := &f.sbix
	if len(t.ppems) == 0 {
		return pngGlyph{}, false
	}
	first, tries := t.choose(ppem), maxSbixTries
	for i := first; i < len(t.ppems) && tries > 0; i, tries = i+1, tries-1 {
		if pg, ok := f.sbixStrikePNG(t.strikes[t.byPPEM[t.ppems[i]]], g); ok {
			return pg, true
		}
	}
	for i := first - 1; i >= 0 && tries > 0; i, tries = i-1, tries-1 {
		if pg, ok := f.sbixStrikePNG(t.strikes[t.byPPEM[t.ppems[i]]], g); ok {
			return pg, true
		}
	}
	return pngGlyph{}, false
}

// sbixStrikePNG locates glyph g's PNG in strike s
// (SBIXStrike::get_glyph_blob and get_png_extents with scale false).
func (f *Font) sbixStrikePNG(s data, g uint32) (pngGlyph, bool) {
	t := &f.sbix
	sppem := int(s.u16(0))
	if s == nil || sppem == 0 {
		return pngGlyph{}, false
	}
	strikeOff := len(t.d) - len(s)
	for retry := 8; ; retry-- {
		if int(g) >= t.numGlyphs {
			return pngGlyph{}, false
		}
		a, b := s.u32(4+4*int(g)), s.u32(4+4*int(g)+4)
		if b <= a || b-a <= 8 || uint64(b) > uint64(len(t.d)-strikeOff) {
			return pngGlyph{}, false
		}
		gl := s[a:b]
		if string(gl[4:8]) == "dupe" {
			if len(gl)-8 >= 2 && retry > 0 {
				g = uint32(gl.u16(8))
				continue
			}
			return pngGlyph{}, false
		}
		if string(gl[4:8]) != "png " {
			return pngGlyph{}, false
		}
		png := gl[8:]
		var w, h uint32
		if len(png) >= 29 { // HarfBuzz reads a whole PNG signature and IHDR
			w, h = png.u32(16), png.u32(20)
		}
		if w >= 65536 || h >= 65536 {
			return pngGlyph{}, false
		}
		x, y := int32(gl.i16(0)), int32(gl.i16(2))
		ext := Extents{XBearing: x, YBearing: int32(h) + y, Width: int32(w), Height: -int32(h)}
		return pngGlyph{png: png, ppemX: sppem, ppemY: sppem, x: int(x), y: int(y), pixExt: ext}, true
	}
}

// scaleExtents converts pixel extents to font units.
func scaleExtents(e Extents, upem, ppemX, ppemY int) Extents {
	sx := float32(upem) / float32(ppemX)
	sy := float32(upem) / float32(ppemY)
	r := func(v int32, s float32) int32 { return clampPos(math.Round(float64(float32(v) * s))) }
	return Extents{XBearing: r(e.XBearing, sx), YBearing: r(e.YBearing, sy), Width: r(e.Width, sx), Height: r(e.Height, sy)}
}

func clampPos(v float64) int32 {
	if v != v {
		return 0
	}
	return int32(min(max(v, math.MinInt32), math.MaxInt32))
}

// bitmapExtents is the bitmap part of hb_ot_get_glyph_extents: sbix,
// then CBDT, in font units.
func (f *Font) bitmapExtents(g uint32, ppem int) (Extents, bool) {
	if f.sbix.hasData() {
		if pg, ok := f.sbixPNG(g, ppem); ok {
			return scaleExtents(pg.pixExt, f.upem, pg.ppemX, pg.ppemY), true
		}
	}
	if f.cbdt != nil {
		if pg, ok := f.cbdtPNG(g, ppem); ok {
			return scaleExtents(pg.pixExt, f.upem, pg.ppemX, pg.ppemY), true
		}
	}
	return Extents{}, false
}

// paintBitmap paints an sbix or CBDT glyph.
func (f *Font) paintBitmap(g uint32, p Painter, opt *PaintOptions) bool {
	for _, find := range []func(uint32, int) (pngGlyph, bool){f.sbixPNG, f.cbdtPNG} {
		pg, ok := find(g, opt.PPEM)
		if !ok {
			continue
		}
		ext, ok := f.bitmapExtents(g, opt.PPEM)
		if ok && p.Image(Image{Data: pg.png, Format: "png", Width: int(pg.pixExt.Width),
			Height: int(-pg.pixExt.Height), Extents: ext}) {
			return true
		}
	}
	return false
}
