package text

import (
	"container/list"
	"math"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radui/gfx"
)

// Renderer draws shaped text onto a gfx.Canvas, rasterizing each glyph
// once per device size and subpixel offset and caching the result. A
// Renderer is not safe for concurrent use; give each window or goroutine
// its own.
type Renderer struct {
	// Budget caps the bytes of cached glyph masks (default 4 MiB), or
	// twice that while Subpixel is set, whose masks are larger. The
	// least recently drawn glyphs are evicted first.
	Budget int

	// NoGamma turns off gamma-correct coverage: glyph masks are blended
	// as rasterized, linearly in sRGB values, as radui 0.2 drew them.
	// Otherwise the coverage of text drawn in one colour is adjusted for
	// the colour's luminance so that light text on dark and dark text on
	// light have the same stem weight (see "Text rendering" in the
	// package documentation).
	//
	// While neither NoGamma nor NoStemDarkening is set, the system
	// decides who gets which: on Linux and the BSDs light text gets
	// neither, on Windows text gets Windows' own correction and no stem
	// darkening, and on macOS strokes
	// are widened as AppKit does instead of both. Setting one of the two
	// leaves the other on for every colour, so set both for plain text.
	NoGamma bool
	// NoStemDarkening turns off stem darkening, the slight emboldening
	// of text under 18 device pixels per em that keeps thin stems from
	// looking grey. It is already off on macOS; for Windows, Linux and
	// the BSDs see NoGamma.
	NoStemDarkening bool

	// Hinting fits glyphs to the pixel grid. The default, HintingNone,
	// draws outlines as they are. Layout does not depend on it, and it
	// may change between draws: both kinds of mask stay cached. With
	// HintingSlight, stem darkening widens hinted glyphs' vertical stems
	// only.
	Hinting Hinting
	// Subpixel is the order of the screen's subpixels, for text drawn
	// with subpixel antialiasing: three times the horizontal resolution,
	// at the cost of faintly coloured edges. The default, SubpixelNone,
	// is grey antialiasing. Set it only for a surface shown pixel for
	// pixel on a screen with that order. Text on pixels that are not
	// opaque, in a gradient or pattern, rotated or skewed, over 1024
	// device pixels, or on a canvas that can't show it (a *gfx.Surface can,
	// and a window.FrameCanvas whose LCDText is true) is grey all the same.
	// Package widget sets it on Painter.Text for a window's frame: to draw
	// into a surface that is then scaled or saved, use a Renderer of your
	// own.
	Subpixel Subpixel
	// LCDFilter is how Subpixel text spreads colour over neighbouring
	// subpixels.
	LCDFilter LCDFilter

	cache map[glyphKey]*list.Element
	lru   list.List // front is most recent; values are *cacheEntry
	bytes int
	out   sfnt.Outline
	path  gfx.Path
	pts   []sfnt.Point // embolden scratch
	idx   [][2]int
	hint  hinter
	level struct { // the levels of the last text colour, for adjustment
		fg         gfx.Color
		ok         bool
		gamma, mac uint8
	}
}

type glyphKey struct {
	font uint64 // Font.serial: the Font itself would stay in memory, file and all (#329)
	id   sfnt.GlyphID
	size uint32 // device em size in 1/64 px
	wide uint32 // the same across, for stretched text; else 0
	sub  uint8  // horizontal subpixel offset in quarter pixels
	fg   uint32 // text colour, for colour glyphs that use it
	// Coverage adjustments: bits 0-3 the gamma level (gammaLevel, 0 for
	// none), bit 4 stem darkening, bit 5 Windows' own gamma. With bit 6,
	// macOS's thickening, bits 0-3 are its level (macLevel) instead, and
	// there is no gamma.
	adj uint8
	// How the mask is made: bit 0 slight hinting.
	mode uint8
}

// Bits of glyphKey.mode.
const (
	modeHinted    = 1 << 0
	modeRGB       = 1 << 1 // subpixel mask in screen order red, green, blue
	modeBGR       = 1 << 2 // or blue, green, red
	modeLight     = 1 << 3 // LCDFilterLight
	modeFullStems = 1 << 4 // hinter.fullStems
)

const (
	adjDarken  = 1 << 4 // stem darkening (darkenAmount)
	adjWindows = 1 << 5 // windowsTables instead of the gamma correction
	adjMac     = 1 << 6 // macOS's thickening (macBold)
)

type cacheEntry struct {
	key  glyphKey
	mask *gfx.Mask   // nil for blank glyphs
	col  *colorEntry // colour glyphs
}

// subpixelMax is the largest device size that gets subpixel positioning;
// bigger glyphs snap to whole pixels, where the difference is invisible.
const subpixelMax = 48

// NewRenderer returns a Renderer with an empty cache.
func NewRenderer() *Renderer {
	return &Renderer{Budget: 4 << 20, cache: make(map[glyphKey]*list.Element)}
}

// DrawLayout draws l with its top left corner at (x, y).
func (r *Renderer) DrawLayout(c gfx.Canvas, l *Layout, x, y float64, paint gfx.Paint) {
	for _, ln := range l.Lines {
		for _, run := range ln.Runs {
			r.drawRun(c, run, l.Text, x+ln.X+run.X, y+ln.Y, paint)
		}
	}
}

// GlyphDrawer is implemented by canvases that draw text as text rather
// than as pixels, such as a PDF or SVG writer, so it stays sharp,
// searchable and copyable. The Renderer offers each run to DrawGlyphs
// before rasterizing it; returning false (a colour font, a transform
// the canvas cannot express) falls back to the usual drawing.
type GlyphDrawer interface {
	// DrawGlyphs draws run with its pen starting at (x, y) on the
	// baseline, in user coordinates. src is the text the run's byte
	// offsets (Run.Start, Glyph.Cluster) index, or "" when unknown.
	DrawGlyphs(run Run, src string, x, y float64, paint gfx.Paint) bool
}

func (r *Renderer) drawRun(c gfx.Canvas, run Run, src string, x, y float64, paint gfx.Paint) {
	if gd, ok := c.(GlyphDrawer); ok && gd.DrawGlyphs(run, src, x, y, paint) {
		return
	}
	r.drawRunPixels(c, run, x, y, paint)
}

// DrawString lays s out on one line with f and draws it with the start of
// its baseline at (x, y).
func (r *Renderer) DrawString(c gfx.Canvas, f *Face, s string, x, y float64, paint gfx.Paint) {
	l := f.Layout(s, Options{Align: AlignLeft})
	r.DrawLayout(c, l, x, y-l.Lines[0].Y, paint)
}

// DrawRun draws a shaped run with its pen starting at (x, y) on the
// baseline.
func (r *Renderer) DrawRun(c gfx.Canvas, run Run, x, y float64, paint gfx.Paint) {
	r.drawRun(c, run, "", x, y, paint)
}

func (r *Renderer) drawRunPixels(c gfx.Canvas, run Run, x, y float64, paint gfx.Paint) {
	if r.cache == nil {
		r.cache = make(map[glyphKey]*list.Element)
	}
	m := c.Transform()
	fg, solid := paint.(gfx.Color)
	if fg == (gfx.Color{}) {
		fg = gfx.RGB(0, 0, 0)
	}
	if m.B != 0 || m.C != 0 || m.A <= 0 || m.D <= 0 || run.Size*max(m.A, m.D) > 1024 {
		// Rotated, skewed, mirrored or huge text: fill outlines directly.
		for _, g := range run.Glyphs {
			if g.Font.isColorGlyph(g.ID) && g.Font.DrawColorGlyph(c, g.ID, run.Size, x+g.X, y+g.Y, fg) {
				continue
			}
			r.fillGlyph(c, g, run.Size, x+g.X, y+g.Y, paint)
		}
		return
	}
	size, wide := uint32(math.Round(run.Size*m.D*64)), uint32(math.Round(run.Size*m.A*64))
	if size == 0 || wide == 0 {
		return
	}
	if wide == size {
		wide = 0
	} // else stretched one way: as high, and hinted as, other text of this size
	var mode uint8
	if r.Hinting == HintingSlight {
		mode = modeHinted
		if systemLook == lookWindows && !r.NoGamma && !r.NoStemDarkening {
			mode |= modeFullStems
		}
	}
	adj := r.adjustment(fg, solid, mode != 0)
	if solid && knowsLCD(c) { // others may not
		switch r.Subpixel {
		case SubpixelRGB:
			mode |= modeRGB
		case SubpixelBGR:
			mode |= modeBGR
		}
		if mode&(modeRGB|modeBGR) != 0 && r.LCDFilter == LCDFilterLight {
			mode |= modeLight
		}
	}
	for _, g := range run.Glyphs {
		p := m.Apply(gfx.Point{X: x + g.X, Y: y + g.Y})
		qx, qy := snapUnit(p.X), snapUnit(p.Y)
		px, py := math.Floor(qx), math.Floor(qy+0.5)
		var sub uint8
		if size <= subpixelMax*64 {
			q := math.Floor((qx-px)*4 + 0.5)
			if q == 4 {
				px++
				q = 0
			}
			sub = uint8(q)
		} else {
			px = math.Floor(qx + 0.5)
		}
		if g.Font.isColorGlyph(g.ID) {
			if wide != 0 {
				if !g.Font.DrawColorGlyph(c, g.ID, run.Size, x+g.X, y+g.Y, fg) {
					r.fillGlyph(c, g, run.Size, x+g.X, y+g.Y, paint)
				}
				continue
			}
			k := glyphKey{g.Font.serial, g.ID, size, 0, sub, uint32(fg.R) | uint32(fg.G)<<8 | uint32(fg.B)<<16 | uint32(fg.A)<<24, adj, 0}
			e := r.entry(g.Font, k, fg)
			switch {
			case e.col == nil:
				// Too big to cache: paint it in place, or its outline
				// if it is over the colour budget.
				if !g.Font.DrawColorGlyph(c, g.ID, run.Size, x+g.X, y+g.Y, fg) {
					r.fillGlyph(c, g, run.Size, x+g.X, y+g.Y, paint)
				}
			case e.col.plain:
				if e.mask != nil {
					c.DrawMask(e.mask, int(px), int(py), paint)
				}
			case e.col.img != nil:
				img := e.col.img
				c.Save()
				c.SetTransform(gfx.Identity)
				c.DrawImage(img, gfx.Rect{X: px + float64(e.col.x), Y: py + float64(e.col.y), W: float64(img.W), H: float64(img.H)})
				c.Restore()
			}
			continue
		}
		mask := r.entry(g.Font, glyphKey{g.Font.serial, g.ID, size, wide, sub, 0, adj, mode}, fg).mask
		if mask != nil {
			c.DrawMask(mask, int(px), int(py), paint)
		}
	}
}

// knowsLCD reports whether c draws LCD masks in colour: a gfx.Surface, or
// a canvas that says so.
func knowsLCD(c gfx.Canvas) bool {
	if _, ok := c.(*gfx.Surface); ok {
		return true
	}
	k, ok := c.(interface{ LCDText() bool })
	return ok && k.LCDText()
}

// snapUnit rounds a device coordinate to 1/256 pixel before it is split
// into a whole pixel and a subpixel offset. Without it a position that
// is mathematically a tie (y.5 for the baseline, a quarter-pixel step
// for x) falls either way with the last bits of float error, which
// depend on the order the offsets were added in: the same text could
// land a pixel apart at two scroll positions a whole number of pixels
// apart, so a scrolled copy of it no longer matched a repaint (#87).
// Ties then round up (floor of v+0.5), the same on both sides of zero,
// so moving text by whole pixels moves its pixels by exactly as much.
// The steps have ties of their own, and fonts have such positions too:
// y+255/512 in a text at 150 %. So their limit is a little off the middle,
// where a sum of such fractions doesn't fall (#580).
func snapUnit(v float64) float64 { return math.Floor(v*256+0.5+1.0/97) / 256 }

// entry returns the cached glyph for k, one of f's, rasterizing it on a miss. A
// colour glyph too big to cache comes back with col nil.
func (r *Renderer) entry(f *Font, k glyphKey, fg gfx.Color) *cacheEntry {
	if e, ok := r.cache[k]; ok {
		r.lru.MoveToFront(e)
		return e.Value.(*cacheEntry)
	}
	ent := &cacheEntry{key: k}
	if f.isColorGlyph(k.id) {
		col, ok := colorGlyph(f, k, fg)
		if !ok {
			return ent
		}
		ent.col = col
		if col.plain { // over the colour budget: the outline's mask
			ent.mask = r.glyphMask(f, k)
		}
	} else {
		ent.mask = r.glyphMask(f, k)
	}
	r.cache[k] = r.lru.PushFront(ent)
	r.bytes += entrySize(ent)
	budget := r.Budget
	if budget <= 0 {
		budget = 4 << 20
	}
	if r.Subpixel != SubpixelNone {
		budget *= 2 // three bytes a pixel
	}
	for r.bytes > budget && r.lru.Len() > 1 {
		old := r.lru.Back()
		oe := old.Value.(*cacheEntry)
		r.lru.Remove(old)
		delete(r.cache, oe.key)
		r.bytes -= entrySize(oe)
	}
	return ent
}

// glyphMask rasterizes the outline of k's glyph, with k's coverage
// adjustments.
func (r *Renderer) glyphMask(f *Font, k glyphKey) *gfx.Mask {
	ppem := float64(k.size) / 64
	scale := ppem / f.upem
	var bold float64
	if k.adj&adjDarken != 0 {
		bold = darkenAmount(f, ppem) / scale // font units
	}
	if k.adj&adjMac != 0 {
		bold = macBold(ppem, k.adj&0xF) / scale
	}
	var size uint32
	if k.mode&modeHinted != 0 {
		size = k.size
		r.hint.fullStems = k.mode&modeFullStems != 0
	}
	if k.wide == 0 {
		r.buildPathBold(f, k.id, scale, float64(k.sub)/4, 0, bold, size)
	} else {
		r.buildPathBold(f, k.id, scale, 0, 0, bold, size)
		r.path.Transform(gfx.Affine{A: float64(k.wide) / float64(k.size), D: 1, E: float64(k.sub) / 4})
	}
	var m *gfx.Mask
	if k.mode&(modeRGB|modeBGR) != 0 {
		m = subpixelMask(&r.path, k.mode&modeBGR != 0, k.mode&modeLight != 0)
	} else {
		m = gfx.RasterizeMask(&r.path, gfx.Identity, 0.05)
	}
	if k.adj&adjMac == 0 {
		applyGamma(m, k.adj)
	}
	return m
}

func entrySize(e *cacheEntry) int {
	n := 64 // map and list overhead, roughly
	if e.mask != nil {
		n += len(e.mask.Pix)
	}
	if e.col != nil && e.col.img != nil {
		n += len(e.col.img.Pix)
	}
	return n
}

// CacheSize returns the number of cached glyphs and their bytes.
func (r *Renderer) CacheSize() (glyphs, bytes int) { return r.lru.Len(), r.bytes }

// buildPath loads a glyph outline into r.path, scaled to pixels with y
// down and offset by (dx, dy).
func (r *Renderer) buildPath(f *Font, id sfnt.GlyphID, scale, dx, dy float64) {
	r.buildPathBold(f, id, scale, dx, dy, 0, 0)
}

// buildPathBold is buildPath with the outline first grown by bold font
// units (embolden) and, with hintSize not 0, its heights hinted for a
// size of hintSize 1/64 pixels per em, which scale must match. A hinted
// outline grows in width only.
func (r *Renderer) buildPathBold(f *Font, id sfnt.GlyphID, scale, dx, dy, bold float64, hintSize uint32) {
	r.path.Reset()
	r.out.Segments = r.out.Segments[:0]
	if f.sf.LoadGlyph(id, &r.out) != nil {
		return
	}
	hinted := hintSize != 0 && r.hint.hint(f, id, r.out.Segments, hintSize)
	if bold > 0 {
		embolden(r.out.Segments, bold, hinted, &r.pts, &r.idx)
	}
	// A synthetic italic leans by its height above the baseline, the
	// hinted height where hinting moved it, so stems stay straight.
	// Colour glyphs are never slanted, not even as outlines.
	slanted := f.upright != nil && !f.isColorGlyph(id)
	pt := func(p sfnt.Point) (x, y float64) {
		if hinted {
			x, y = float64(p.X)*scale+dx, -float64(r.hint.y(p.Y))/64+dy
		} else {
			x, y = float64(p.X)*scale+dx, -float64(p.Y)*scale+dy
		}
		if slanted {
			x += obliqueSlant * (dy - y)
		}
		return x, y
	}
	open := false
	for _, s := range r.out.Segments {
		switch s.Op {
		case sfnt.MoveTo:
			if open {
				r.path.Close()
			}
			x, y := pt(s.Args[0])
			r.path.MoveTo(x, y)
			open = true
		case sfnt.LineTo:
			x, y := pt(s.Args[0])
			r.path.LineTo(x, y)
		case sfnt.QuadTo:
			cx, cy := pt(s.Args[0])
			x, y := pt(s.Args[1])
			r.path.QuadTo(cx, cy, x, y)
		case sfnt.CubicTo:
			ax, ay := pt(s.Args[0])
			bx, by := pt(s.Args[1])
			x, y := pt(s.Args[2])
			r.path.CubicTo(ax, ay, bx, by, x, y)
		}
	}
	if open {
		r.path.Close()
	}
}

// fillGlyph fills a glyph outline in user space through the canvas
// transform.
func (r *Renderer) fillGlyph(c gfx.Canvas, g Glyph, size, x, y float64, paint gfx.Paint) {
	r.buildPath(g.Font, g.ID, size/g.Font.upem, x, y)
	if !r.path.Empty() {
		c.Fill(&r.path, paint)
	}
}

// GlyphPath returns the outline of g at the given em size, with its pen at
// (x, y) on the baseline, in logical pixels with y down. It is slanted as
// g's Font is drawn (Font.SyntheticSlant).
func GlyphPath(g Glyph, size, x, y float64) *gfx.Path {
	var r Renderer
	r.buildPath(g.Font, g.ID, size/g.Font.upem, x, y)
	return &r.path
}
