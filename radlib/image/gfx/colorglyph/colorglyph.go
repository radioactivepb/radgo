package colorglyph

import (
	"encoding/binary"
	"errors"
	"math"
	"sync"

	fontcolor "git.radon.win/radon/radgo/radlib/font/color"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// Errors from Rasterize for a colour glyph it does not paint.
//
// Experimental: new in 0.4.
var (
	// ErrTooLarge: the image would have more pixels a side than asked
	// for. The caller can paint the glyph in place with Draw.
	ErrTooLarge = errors.New("colorglyph: glyph too large")
	// ErrTooComplex: painting the glyph would cost more than the budget
	// Draw describes. The caller can fill the glyph's outline instead.
	ErrTooComplex = errors.New("colorglyph: glyph too complex")
	// ErrNotColor: the glyph has no colour description.
	ErrNotColor = errors.New("colorglyph: not a colour glyph")
)

// Font draws the colour glyphs of one font. It is safe for concurrent
// use. It keeps up to 16 MiB of decoded bitmap glyphs, so keep one Font
// for each font rather than making it anew.
//
// Experimental: new in 0.4.
type Font struct {
	sf      *sfnt.Font
	col     *fontcolor.Font
	color   bool
	upem    float64
	bitmaps bitmapCache

	// strikeRecords is the number of index records in the CBLC table.
	// Finding a glyph's bitmap goes through them, so IsColorGlyph
	// remembers its answers (at most one a glyph) and painting counts
	// them as work.
	strikeRecords int64
	mu            sync.Mutex
	isColor       map[sfnt.GlyphID]bool
}

// New reads the colour tables of sf. Missing or malformed ones count as
// absent. For an instance of a variable font (sfnt.Font.Instance) the
// glyphs are drawn at that instance.
//
// Experimental: new in 0.4.
func New(sf *sfnt.Font) *Font {
	f := &Font{sf: sf, col: fontcolor.New(sf), upem: float64(sf.UnitsPerEm())}
	if f.upem <= 0 {
		f.upem = 1000
	}
	_, colr := f.col.HasCOLR()
	f.color = colr || f.col.HasBitmaps()
	if b := sf.Table("CBLC"); f.color && len(b) >= 8 {
		// The header, then 48 bytes a strike with the number of its
		// records at 8.
		n := min(int(min(binary.BigEndian.Uint32(b[4:]), 1<<16)), (len(b)-8)/48)
		for i := range n {
			// A record is 8 bytes; more than fit are not read.
			f.strikeRecords += int64(min(binary.BigEndian.Uint32(b[8+48*i+8:]), uint32(len(b)/8)))
		}
	}
	return f
}

// Sfnt returns the font given to New, for the glyphs' outlines.
//
// Experimental: new in 0.4.
func (f *Font) Sfnt() *sfnt.Font { return f.sf }

// Color returns the font's colour tables, for painting a glyph with
// another backend.
//
// Experimental: new in 0.4.
func (f *Font) Color() *fontcolor.Font { return f.col }

// HasColor reports whether the font has any colour glyphs.
//
// Experimental: new in 0.4.
func (f *Font) HasColor() bool { return f.color }

// IsColorGlyph reports whether glyph id has a colour description: a
// COLR version 0 or 1 paint, or an sbix or CBDT bitmap. Others are plain
// outlines.
//
// Experimental: new in 0.4.
func (f *Font) IsColorGlyph(id sfnt.GlyphID) bool {
	if !f.color {
		return false
	}
	f.mu.Lock()
	c, ok := f.isColor[id]
	f.mu.Unlock()
	if ok {
		return c
	}
	c = f.col.IsColorGlyph(id)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.isColor == nil {
		f.isColor = map[sfnt.GlyphID]bool{}
	}
	f.isColor[id] = c
	return c
}

// Bounds returns the box colour glyph id covers when drawn with an em
// size of size by [Font.Draw], relative to the pen on the baseline, y
// down, in the same units as size. The box is the font's own: the
// bitmap's extents, or the COLR clip box, or else the painted area, as
// HarfBuzz's hb_font_get_glyph_extents gives it.
//
// size also picks the bitmap strike (the smallest at least size pixels
// per em), so call it with the device size when the canvas is scaled.
// It returns false when id has no colour description or no bounds.
//
// Experimental: new in 0.4.
func (f *Font) Bounds(id sfnt.GlyphID, size float64) (gfx.Rect, bool) {
	if !f.IsColorGlyph(id) || !(size > 0) || math.IsInf(size, 0) {
		return gfx.Rect{}, false
	}
	ext, ok := f.colorExtents(id, size)
	if !ok {
		return gfx.Rect{}, false
	}
	k := size / f.upem
	return gfx.Rect{
		X: float64(ext.XBearing) * k,
		Y: -float64(ext.YBearing) * k,
		W: float64(ext.Width) * k,
		H: -float64(ext.Height) * k,
	}, true
}

// Options bounds the work of drawing many glyphs. A nil *Options or a
// zero MaxWork leaves only the bound on each glyph.
//
// Experimental: new in 0.4.
type Options struct {
	// MaxWork is the most work allowed, in units of a few nanoseconds,
	// with what Work holds already. Draw paints no glyph that would go
	// past it.
	MaxWork int64
	// Work, if not nil, has the work done added to it: what the budget
	// of one glyph counts, reading the glyph's paint and finding and
	// decoding its bitmap. For a glyph refused as over a budget it is
	// what finding that out took. The last glyph can take it somewhat
	// past MaxWork.
	Work *int64
}

// Draw paints colour glyph id onto c with an em size of size and the pen
// at (x, y) on the baseline, all in c's user space: the canvas's current
// transform and clip apply. COLR version 0 and 1 glyphs are painted with
// gfx paths, gradients and layers, so they stay sharp at any size; sbix
// and CBDT bitmaps take the smallest strike at least the device size
// (else the largest) and are scaled, reduced by whole factors first so
// that shrinking does not alias. fg is the colour for palette index
// 0xFFFF (the text colour). opts may be nil.
//
// The glyph is painted on a surface of its own, the size of its bounds
// in device pixels (as [Font.Bounds] gives them, plus a pixel, within
// c's clip), which is then drawn onto c once. So the glyph blends with c
// as one image, under c's alpha, blend mode and clip, and the time and
// memory it costs follow the glyph's size, never the canvas's.
//
// It reports whether it drew a colour description: false, with nothing
// drawn, when id has none (the caller then fills the outline). It also
// reports false, with nothing drawn, for a glyph that would cost more
// than opts allows or than a fixed budget: more than 16 groups (COLR
// PaintComposite layers) open at once, more than 16 Mi pixels in the
// glyph's surface and its open groups, more than 256 Ki outline
// segments, or more than 64 Mi units of work in all. A unit is a pixel
// filled with a colour, clipped or composited; gradients, blend modes
// and the edges of outlines count as several. A font made to be slow
// goes over the budget, and so can a real glyph that is both very large
// and very complex: a glyph 1000 pixels a side may cover its whole box
// sixty times in flat colour, or a dozen times through clips and
// gradients, and one of more than 16 Mi pixels (4096 x 4096) is never
// painted, nor one with a colour line of 65535 stops.
//
// It keeps no cache of the painted glyph; see [Font.Rasterize]. Bitmap
// glyphs are decoded once, though, while f keeps them, and a bitmap of
// more than 1024 pixels a side draws nothing.
// c is for one goroutine at a time.
//
// Experimental: new in 0.4.
func (f *Font) Draw(c gfx.Canvas, id sfnt.GlyphID, size, x, y float64, fg gfx.Color, opts *Options) bool {
	if !f.IsColorGlyph(id) {
		return false
	}
	if !(size > 0) || math.IsInf(size, 0) {
		return true
	}
	m := c.Transform()
	k := size / f.upem
	xf := gfx.Affine{A: k, D: -k, E: x, F: y}.Then(m)
	ppem := size * math.Hypot(m.A, m.B)
	ext, bounded := f.colorExtents(id, ppem)
	return paintColor(c, f, id, xf, ppem, fg, ext, bounded, false, opts)
}

// An Image is a colour glyph painted by [Font.Rasterize].
//
// Experimental: new in 0.4.
type Image struct {
	// Surface holds the pixels, nil when the glyph draws nothing.
	Surface *gfx.Surface
	// X and Y place the surface's top left corner, in pixels from the
	// whole pixel the pen is in.
	X, Y int
}

// Rasterize paints colour glyph id as an image, for a glyph cache, with
// an em of size pixels and the pen sub pixels (0 to 1) to the right of a
// whole pixel. fg is as in Draw. It returns ErrTooLarge when the image
// would be more than maxSide pixels a side, ErrTooComplex when the glyph
// is over the budget Draw describes or what opts allows, and ErrNotColor.
// opts may be nil.
//
// Experimental: new in 0.4.
func (f *Font) Rasterize(id sfnt.GlyphID, size, sub float64, fg gfx.Color, maxSide int, opts *Options) (Image, error) {
	if !f.IsColorGlyph(id) {
		return Image{}, ErrNotColor
	}
	scale := size / f.upem
	ext, bounded := f.colorExtents(id, size)
	var x0, y0, x1, y1 float64
	if bounded {
		x0 = math.Floor(float64(ext.XBearing)*scale+sub) - 1
		y0 = math.Floor(-float64(ext.YBearing)*scale) - 1
		x1 = math.Ceil(float64(ext.XBearing+ext.Width)*scale+sub) + 1
		y1 = math.Ceil(-float64(ext.YBearing+ext.Height)*scale) + 1
	} else {
		// No known bounds: the em box, generously.
		x0, y0 = math.Floor(-0.25*size), math.Floor(-1.25*size)
		x1, y1 = math.Ceil(1.5*size), math.Ceil(0.5*size)
	}
	w, h := x1-x0, y1-y0
	if !(w > 0 && h > 0) || w > float64(maxSide) || h > float64(maxSide) {
		return Image{}, ErrTooLarge
	}
	if w*h > colorMaxGroupPixels {
		return Image{}, ErrTooComplex
	}
	c := &lazySurface{w: int(w), h: int(h)}
	xf := gfx.Affine{A: scale, D: -scale, E: sub - x0, F: -y0}
	if !paintColor(c, f, id, xf, size, fg, ext, bounded, true, opts) {
		return Image{}, ErrTooComplex
	}
	im := Image{X: int(x0), Y: int(y0)}
	s := c.s
	if s == nil {
		return im, nil // the glyph draws nothing
	}
	for i := 3; i < len(s.Pix); i += 4 {
		if s.Pix[i] != 0 {
			im.Surface = s
			break
		}
	}
	return im, nil
}

// lazySurface stands for Rasterize's surface while the glyph's work is
// counted, so that one refused does not cost making it.
type lazySurface struct {
	gfx.Canvas // nil: only Size is called
	w, h       int
	s          *gfx.Surface
}

func (l *lazySurface) Size() (w, h int) { return l.w, l.h }
