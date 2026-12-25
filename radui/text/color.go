package text

import (
	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/image/gfx/colorglyph"
	"git.radon.win/radon/radgo/radui/gfx"
)

// Colour glyphs (emoji) are painted by radlib's image/gfx/colorglyph.
// The Renderer caches each glyph as a small premultiplied image per
// device size.

// IsColor reports whether the font has colour glyphs.
func (f *Font) IsColor() bool { return f.mayColor() && f.data().col != nil }

// mayColor is IsColor without reading the file: false says that the font
// has no colour glyphs.
func (f *Font) mayColor() bool { return f.head == nil || f.head.color }

// IsColorGlyph reports whether glyph id has a colour description: a
// COLR version 0 or 1 paint, or an sbix or CBDT bitmap. Such glyphs are
// drawn with [Font.DrawColorGlyph]; others are plain outlines.
func (f *Font) IsColorGlyph(id sfnt.GlyphID) bool { return f.isColorGlyph(id) }

// isColorGlyph reports whether glyph id is drawn in colour.
func (f *Font) isColorGlyph(id sfnt.GlyphID) bool {
	return f.IsColor() && f.data().col.IsColorGlyph(id)
}

// ColorGlyphBounds returns the box colour glyph id covers when drawn with
// an em size of size by [Font.DrawColorGlyph], relative to the pen on the
// baseline, y down, in the same units as size. The box is the font's
// own: the bitmap's extents, or the COLR clip box, or else the painted
// area, as HarfBuzz's hb_font_get_glyph_extents gives it. An app that
// fits a glyph into a cell scales size by the cell over this box.
//
// size also picks the bitmap strike (the smallest at least size pixels
// per em), so call it with the device size when the canvas is scaled.
// It returns false when id has no colour description or no bounds.
func (f *Font) ColorGlyphBounds(id sfnt.GlyphID, size float64) (gfx.Rect, bool) {
	if !f.IsColor() {
		return gfx.Rect{}, false
	}
	return f.data().col.Bounds(id, size)
}

// DrawColorGlyph paints colour glyph id of f onto c with an em size of
// size and the pen at (x, y) on the baseline, all in c's user space: the
// canvas's current transform (scale, rotation, clip) applies, as it does
// for [Renderer.DrawRun]. COLR version 0 and 1 glyphs are painted with
// gfx paths, gradients and layers, so they stay sharp at any size;
// sbix and CBDT bitmaps take the smallest strike at least the device
// size (else the largest) and are scaled, reduced by whole factors first
// so that shrinking does not alias. fg is the colour for palette index
// 0xFFFF (the text colour).
//
// The glyph is painted on a surface of its own, the size of its bounds
// in device pixels (as [Font.ColorGlyphBounds] gives them, plus a pixel,
// within c's clip), which is then drawn onto c once. So the glyph blends
// with c as one image, under c's alpha, blend mode and clip, and the
// time and memory it costs follow the glyph's size, never the canvas's.
//
// It reports whether it drew a colour description: false, with nothing
// drawn, when id has none (the caller then fills the outline). It also
// reports false, with nothing drawn, for a glyph that would cost more
// than a fixed budget to paint: more than 16 groups (COLR PaintComposite
// layers) open at once, more than 16 Mi pixels in the glyph's surface
// and its open groups, more than 256 Ki outline segments, or more than
// 64 Mi units of work in all. A unit is a pixel filled with a colour,
// clipped or composited; gradients, blend modes and the edges of
// outlines count as several. A font made to be slow goes over the
// budget, and so can a real glyph that is both very large and very
// complex: a glyph 1000 pixels a side may cover its whole box sixty
// times in flat colour, or a dozen times through clips and gradients,
// and one of more than 16 Mi pixels (4096 x 4096) is never painted,
// nor one with a colour line of 65535 stops. The caller then fills the
// glyph's outline as for any other glyph, as the Renderer does; a COLR
// base glyph's own outline is often empty, and then that draws nothing.
//
// It keeps no cache of the painted glyph: an app that draws the same
// glyph often (a terminal's cells) paints it once onto a [gfx.Surface]
// and draws that. Bitmap glyphs are decoded once, though: f keeps its
// decoded bitmaps, up to 16 MiB of them, and a bitmap of more than
// 1024 pixels a side draws nothing.
// f may be used from many goroutines at once; c is for one goroutine at
// a time.
func (f *Font) DrawColorGlyph(c gfx.Canvas, id sfnt.GlyphID, size, x, y float64, fg gfx.Color) bool {
	return f.IsColor() && f.data().col.Draw(c, id, size, x, y, fg, nil)
}

// maxColorGlyph caps the side of a cached colour glyph, in device
// pixels; bigger ones are painted each time they are drawn.
const maxColorGlyph = 512

// colorEntry is a cached colour glyph: an image placed at (x, y) device
// pixels from the pen position.
type colorEntry struct {
	img   *gfx.Surface // nil when the glyph draws nothing
	x, y  int
	plain bool // over the colour budget: draw the outline instead
}

// colorGlyph rasterizes a colour glyph at device em size (k.size/64),
// with the pen at k.sub quarter pixels, or returns false if it is too big
// to cache.
func colorGlyph(f *Font, k glyphKey, fg gfx.Color) (*colorEntry, bool) {
	im, err := f.data().col.Rasterize(k.id, float64(k.size)/64, float64(k.sub)/4, fg, maxColorGlyph, nil)
	switch err {
	case nil:
		return &colorEntry{img: im.Surface, x: im.X, y: im.Y}, true
	case colorglyph.ErrTooLarge:
		return nil, false
	}
	return &colorEntry{plain: true}, true
}
