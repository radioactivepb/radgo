// Package pdfcanvas draws radui graphics into PDF pages: a gfx.Canvas
// over a page of radlib-go's doc/pdf writer. Paths, fills and strokes
// become PDF vector graphics, text becomes real text in embedded font
// subsets (searchable and copyable), and images are embedded. What PDF
// cannot express directly (gradients, shadows, colour emoji glyph
// bitmaps) is rasterized at the canvas's resolution and placed as an
// image, so everything a widget paints appears.
//
// # Quick start
//
// Draw a rectangle on an A4 page and write the file:
//
//	w := pdf.NewWriter(f, nil)
//	doc := pdfcanvas.NewDocument(w)
//	c := doc.NewCanvas(w.NewPage(pdf.A4), nil)
//	c.Scale(0.75, 0.75) // CSS pixels to points
//	c.FillRect(gfx.Rect{X: 10, Y: 10, W: 100, H: 50}, gfx.RGB(0, 120, 215))
//	w.Close()
//
// The canvas's device space is points times Resolution, so pixel-based
// fallbacks stay sharp; coordinates reach the page divided by
// Resolution and moved by Origin.
//
// Package widget/pdfexport uses it to print widget trees, such as a
// Markdown document, across pages.
//
// Use it to draw your own vector graphics into a PDF. To print a widget
// tree with page breaks, use widget/pdfexport, which builds on it; to
// write PDF without gfx (forms, raw page content), use radlib-go's
// doc/pdf directly. A Canvas and its Document are for one goroutine at a
// time, and the canvas draws only until the writer is closed.
//
// A synthetic italic (text.Font.SyntheticSlant) is written as the upright
// font, one subset for both, sheared about each line's baseline.
//
// # Known limits
//
// The page text (what search, copy and screen readers get) comes from
// each font's ToUnicode map, filled per shaping cluster; no ActualText
// marked content is written. When one cluster's glyphs come from different
// fonts, such as a base letter from the primary font and its combining
// mark from a fallback font, the cluster's whole text is attached to
// its first glyph in glyph order, and the glyphs from the other font
// carry no text. Copying only the second font's glyphs copies
// nothing, and if the first font is not drawn as PDF text (a colour
// font, say) the cluster's text is missing.
// Glyphs not drawn as PDF text (colour emoji, fonts without outlines,
// rotated or non-solid text) carry no text at all. Glyphs of fonts whose
// license forbids embedding (see pdf.ErrNotEmbeddable), and of fonts
// doc/pdf cannot embed yet (CFF2 outlines, an instance of a variable CFF
// font), are drawn as vector paths, and their text is written over them
// in an invisible font, so it copies but their glyph shapes are not in
// the file as a font. Each such outline is in the file once, as a form
// XObject placed wherever the glyph is used, but the file is still
// several times the size of one with the font embedded. Rotated, skewed
// or non-solid text is not drawn this way: its outlines or pixels are
// written at every use. A font that only forbids subsetting is embedded
// whole where doc/pdf can (see pdf.Writer.AddFont), which may add
// megabytes for a font with many glyphs.
// Each use of a glyph keeps its own text (doc/pdf gives a glyph drawn
// with different texts a code for each), so a letter or mark that is
// part of a cluster in one place and alone in another copies correctly
// in both, right-to-left text with marks included.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package pdfcanvas

import (
	"crypto/sha256"
	"errors"
	"image"
	"image/color"
	"math"
	"sort"

	"git.radon.win/radon/radgo/internal/pdfglyph"
	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// Options configure a Canvas.
type Options struct {
	// Resolution is device pixels per point: how finely rasterized
	// fallbacks are drawn, and the unit of Size and DrawMask. 0 means 4
	// (288 pixels per inch).
	Resolution float64
	// Origin is where the canvas's (0, 0) lies on the page, in points;
	// a page margin.
	Origin gfx.Point
	// Width and Height are the drawable area in points; 0 means the rest
	// of the page from Origin.
	Width, Height float64
}

// Document holds what the canvases of one PDF share: the writer, the
// embedded fonts and images. Make one per pdf.Writer. It holds a small
// record per embedded image, not the images.
type Document struct {
	w *pdf.Writer
	// By font file, so that a synthetic italic (text.Font.SyntheticSlant)
	// shares the upright font's subset.
	fonts map[*sfnt.Font]*pdf.Font
	bad   map[*sfnt.Font]bool // no outlines to embed or draw: drawn the usual way
	// paths are the fonts doc/pdf does not embed, for their license
	// (#293) or their format (#320), whose glyphs DrawGlyphs draws as
	// paths under invisible text in blank.
	paths  map[*sfnt.Font]bool
	blank  *pdf.Font // blankSfnt, once embedded; see textFont
	images map[imageKey]*pdf.Image
}

// imageKey names an image by its content, so that a surface changed
// since it was drawn is embedded anew and equal pixels from any surface
// are embedded once (issue #16). SHA-256 rather than a cheaper hash: a
// collision would silently print the wrong picture.
type imageKey struct {
	w, h int
	sum  [sha256.Size]byte // over the visible pixels, W*4 bytes per row
}

// keyOf returns s's content key. It hashes only the W*4 bytes of each
// row, so a surface whose Stride is wider (a sub-surface, or padding)
// keys the same as a tight copy of its pixels. ok is false when Pix is
// too short for W, H and Stride.
func keyOf(s *gfx.Surface) (k imageKey, ok bool) {
	k.w, k.h = s.W, s.H
	row := s.W * 4
	if s.W <= 0 || s.H <= 0 || s.Stride < row || len(s.Pix) < (s.H-1)*s.Stride+row {
		return k, false
	}
	h := sha256.New()
	for y := 0; y < s.H; y++ {
		off := y * s.Stride
		h.Write(s.Pix[off : off+row])
	}
	h.Sum(k.sum[:0])
	return k, true
}

// NewDocument returns a Document drawing with w.
func NewDocument(w *pdf.Writer) *Document {
	return &Document{w: w, fonts: map[*sfnt.Font]*pdf.Font{}, bad: map[*sfnt.Font]bool{},
		paths: map[*sfnt.Font]bool{}, images: map[imageKey]*pdf.Image{}}
}

// Writer returns the PDF writer the Document draws with. Close it, not the
// Document, to finish the file.
func (d *Document) Writer() *pdf.Writer { return d.w }

func (d *Document) font(f *text.Font) *pdf.Font {
	sf := f.Sfnt()
	if pf := d.fonts[sf]; pf != nil {
		return pf
	}
	if d.bad[sf] || d.paths[sf] || f.IsColor() {
		return nil
	}
	pf, err := d.w.AddFont(sf)
	if err != nil {
		// doc/pdf refuses a font whose license forbids embedding
		// (pdf.ErrNotEmbeddable, #293), and cannot subset some formats,
		// such as the CFF2 outlines of Fedora's Noto Sans CJK
		// (errors.ErrUnsupported, #320). Either way the outlines are
		// drawn as paths instead, and the text kept.
		if (errors.Is(err, errors.ErrUnsupported) || errors.Is(err, pdf.ErrNotEmbeddable)) && sf.HasOutlines() {
			d.paths[sf] = true
		} else {
			d.bad[sf] = true
		}
		return nil
	}
	d.fonts[sf] = pf
	return pf
}

// textFont returns the blank font embedded for the text of glyphs drawn
// as paths, or nil if it cannot be embedded.
func (d *Document) textFont() *pdf.Font {
	if d.blank == nil {
		sf, err := blankSfnt()
		if err != nil {
			return nil
		}
		if d.blank, err = d.w.AddFont(sf); err != nil {
			d.blank = nil
		}
	}
	return d.blank
}

// Canvas is a gfx.Canvas drawing on one PDF page. It also implements
// text.GlyphDrawer. Like the page it draws on, it is for one goroutine.
type Canvas struct {
	doc    *Document
	w      *pdf.Writer
	page   *pdf.Canvas
	res    float64
	origin gfx.Point
	size   gfx.Point // drawable area in points

	st    state
	stack []state
	depth int            // PDF graphics states pushed for the clips in st.clips
	text  *text.Renderer // for the parts of runs drawn as pixels
}

type state struct {
	xf    gfx.Affine
	alpha float64
	clips []*gfx.Path // in page points, outermost first
}

// NewCanvas returns a canvas on page, a page of the document's writer.
func (d *Document) NewCanvas(page *pdf.Canvas, opt *Options) *Canvas {
	var o Options
	if opt != nil {
		o = *opt
	}
	if o.Resolution <= 0 {
		o.Resolution = 4
	}
	ps := page.Size()
	if o.Width <= 0 {
		o.Width = ps.Width - o.Origin.X
	}
	if o.Height <= 0 {
		o.Height = ps.Height - o.Origin.Y
	}
	c := &Canvas{
		doc: d, w: d.w, page: page, res: o.Resolution, origin: o.Origin,
		size: gfx.Point{X: o.Width, Y: o.Height}, text: text.NewRenderer(),
	}
	c.st = state{xf: gfx.Identity, alpha: 1}
	return c
}

// Page returns the PDF page the canvas draws on, for adding links or
// drawing with doc/pdf directly.
func (c *Canvas) Page() *pdf.Canvas { return c.page }

// Resolution returns the device pixels per point.
func (c *Canvas) Resolution() float64 { return c.res }

// ToPage converts a point in user coordinates (under the current
// transform) to page points, for placing links and destinations.
func (c *Canvas) ToPage(p gfx.Point) gfx.Point { return c.emit().Apply(p) }

// emit is the transform from user coordinates to page points.
func (c *Canvas) emit() gfx.Affine {
	return c.st.xf.Then(gfx.Affine{A: 1 / c.res, D: 1 / c.res, E: c.origin.X, F: c.origin.Y})
}

// deviceToPage converts device pixels to page points.
func (c *Canvas) deviceToPage() gfx.Affine {
	return gfx.Affine{A: 1 / c.res, D: 1 / c.res, E: c.origin.X, F: c.origin.Y}
}

// Size returns the drawable area in device pixels.
func (c *Canvas) Size() (w, h int) {
	return int(math.Ceil(c.size.X * c.res)), int(math.Ceil(c.size.Y * c.res))
}

// Save pushes the transform, clip and alpha; Restore pops them.
func (c *Canvas) Save() {
	c.stack = append(c.stack, c.st)
	c.st.clips = c.st.clips[:len(c.st.clips):len(c.st.clips)]
}

// Restore pops the state saved by the matching Save or SaveLayer.
func (c *Canvas) Restore() {
	if len(c.stack) == 0 {
		return
	}
	prev := c.st.clips
	c.st = c.stack[len(c.stack)-1]
	c.stack = c.stack[:len(c.stack)-1]
	if !sameClips(prev, c.st.clips) {
		c.applyClips()
	}
}

func sameClips(a, b []*gfx.Path) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// applyClips makes the PDF clip match st.clips.
func (c *Canvas) applyClips() {
	for ; c.depth > 0; c.depth-- {
		c.page.Restore()
	}
	for _, p := range c.st.clips {
		c.page.Save()
		c.depth++
		c.path(p)
		if p.Rule == gfx.EvenOdd {
			c.page.ClipEvenOdd()
		} else {
			c.page.Clip()
		}
	}
}

// SaveLayer saves and dims what follows by alpha. Blend modes are not
// kept: PDF draws normally.
func (c *Canvas) SaveLayer(alpha float64, mode gfx.BlendMode) {
	c.Save()
	c.st.alpha *= alpha
}

// SaveFilterLayer is SaveLayer; the filter is not applied.
func (c *Canvas) SaveFilterLayer(alpha float64, mode gfx.BlendMode, f gfx.Filter) {
	c.SaveLayer(alpha, mode)
}

// SetAlpha sets the opacity applied to what is drawn next.
func (c *Canvas) SetAlpha(a float64) { c.st.alpha = a }

// SetBlendMode does nothing: PDF output always draws source over.
func (c *Canvas) SetBlendMode(gfx.BlendMode) {}

// Transform returns the current transform.
func (c *Canvas) Transform() gfx.Affine { return c.st.xf }

// SetTransform replaces the current transform.
func (c *Canvas) SetTransform(m gfx.Affine) { c.st.xf = m }

// Concat applies m before the current transform.
func (c *Canvas) Concat(m gfx.Affine) { c.st.xf = m.Then(c.st.xf) }

// Translate moves the origin by (x, y), in the canvas's current coordinates
// (so after a Scale, the units are scaled), for what is drawn next.
func (c *Canvas) Translate(x, y float64) { c.Concat(gfx.Translate(x, y)) }

// Scale multiplies the scale of what is drawn next by sx horizontally and sy
// vertically, about the current origin.
func (c *Canvas) Scale(sx, sy float64) { c.Concat(gfx.Scale(sx, sy)) }

// Rotate turns what is drawn next by rad radians.
func (c *Canvas) Rotate(rad float64) { c.Concat(gfx.Rotate(rad)) }

// ClipRect narrows the clip to r, a rectangle in the current coordinates
// (the transform applies). It is ClipPath of a rectangle.
func (c *Canvas) ClipRect(r gfx.Rect) { c.ClipPath(new(gfx.Path).Rect(r)) }

// BackdropFilter does nothing: a PDF page cannot be read back to blur
// what is behind.
func (c *Canvas) BackdropFilter(*gfx.Path, gfx.Filter) {}

// ClipPath intersects the clip with a path.
func (c *Canvas) ClipPath(p *gfx.Path) {
	q := p.Clone().Transform(c.emit())
	c.st.clips = append(c.st.clips, q)
	c.page.Save()
	c.depth++
	c.path(q)
	if q.Rule == gfx.EvenOdd {
		c.page.ClipEvenOdd()
	} else {
		c.page.Clip()
	}
}

// ResetClip removes every clip set so far.
func (c *Canvas) ResetClip() {
	c.st.clips = nil
	c.applyClips()
}

// Clear fills the canvas's whole area (Options.Width by Options.Height
// points from Options.Origin) with col. The transform does not apply.
func (c *Canvas) Clear(col gfx.Color) {
	c.page.Rect(c.origin.X, c.origin.Y, c.size.X, c.size.Y)
	c.page.SetFillColor(c.color(col))
	c.page.Fill()
}

func (c *Canvas) color(col gfx.Color) color.NRGBA {
	return color.NRGBA{R: col.R, G: col.G, B: col.B, A: uint8(math.Round(float64(col.A) * clamp01(c.st.alpha)))}
}

func clamp01(v float64) float64 { return math.Max(0, math.Min(1, v)) }

// path emits p, already in page points, as the current PDF path.
func (c *Canvas) path(p *gfx.Path) {
	cur := gfx.Point{}
	p.Walk(func(op gfx.PathOp, pts []gfx.Point) {
		switch op {
		case gfx.PathMoveTo:
			c.page.MoveTo(pts[0].X, pts[0].Y)
			cur = pts[0]
		case gfx.PathLineTo:
			c.page.LineTo(pts[0].X, pts[0].Y)
			cur = pts[0]
		case gfx.PathQuadTo:
			q, e := pts[0], pts[1]
			c.page.CurveTo(cur.X+2.0/3*(q.X-cur.X), cur.Y+2.0/3*(q.Y-cur.Y),
				e.X+2.0/3*(q.X-e.X), e.Y+2.0/3*(q.Y-e.Y), e.X, e.Y)
			cur = e
		case gfx.PathCubicTo:
			c.page.CurveTo(pts[0].X, pts[0].Y, pts[1].X, pts[1].Y, pts[2].X, pts[2].Y)
			cur = pts[2]
		case gfx.PathClose:
			c.page.ClosePath()
		}
	})
}

// FillRect fills r, in the current coordinates, with paint: vector for a
// colour, rasterized for other paints, as Fill does.
func (c *Canvas) FillRect(r gfx.Rect, paint gfx.Paint) {
	c.Fill(new(gfx.Path).Rect(r), paint)
}

// Fill fills a path: in PDF vector form for a colour, rasterized for
// other paints.
func (c *Canvas) Fill(p *gfx.Path, paint gfx.Paint) {
	col, ok := solid(paint)
	if !ok {
		c.raster(p.Clone().Transform(c.st.xf).Bounds(), func(s *gfx.Surface) { s.Fill(p, paint) })
		return
	}
	if col.A == 0 {
		return
	}
	c.path(p.Clone().Transform(c.emit()))
	c.page.SetFillColor(c.color(col))
	if p.Rule == gfx.EvenOdd {
		c.page.FillEvenOdd()
	} else {
		c.page.Fill()
	}
}

// Stroke strokes p with the style st and paint: in PDF vector form for a
// colour, rasterized for other paints, as Fill does. A zero st.Width
// strokes with width 1.
func (c *Canvas) Stroke(p *gfx.Path, st gfx.StrokeStyle, paint gfx.Paint) {
	col, ok := solid(paint)
	if !ok {
		w := st.Width
		if w == 0 {
			w = 1
		}
		b := p.Clone().Transform(c.st.xf).Bounds()
		k := math.Sqrt(math.Abs(c.st.xf.Det())) * w
		b = gfx.Rect{X: b.X - k, Y: b.Y - k, W: b.W + 2*k, H: b.H + 2*k}
		c.raster(b, func(s *gfx.Surface) { s.Stroke(p, st, paint) })
		return
	}
	if col.A == 0 {
		return
	}
	m := c.emit()
	k := math.Sqrt(math.Abs(m.Det()))
	w := st.Width
	if w == 0 {
		w = 1
	}
	c.page.Save()
	c.page.SetLineWidth(w * k)
	c.page.SetLineCap(pdf.LineCap(st.Cap))
	c.page.SetLineJoin(pdf.LineJoin(st.Join))
	if st.MiterLimit > 0 {
		c.page.SetMiterLimit(st.MiterLimit)
	}
	if len(st.Dash) > 0 {
		d := make([]float64, len(st.Dash))
		for i, v := range st.Dash {
			d[i] = v * k
		}
		c.page.SetDash(st.DashOffset*k, d...)
	}
	c.path(p.Clone().Transform(m))
	c.page.SetStrokeColor(c.color(col))
	c.page.Stroke()
	c.page.Restore()
}

// solid reports the colour of a paint that is a plain colour.
func solid(p gfx.Paint) (gfx.Color, bool) {
	switch v := p.(type) {
	case gfx.Color:
		return v, true
	case *gfx.Color:
		return *v, true
	}
	return gfx.Color{}, false
}

// raster draws with draw on a surface covering the device rectangle b
// (clipped to the drawable area) and places it as an image. The
// surface draws with the current alpha (SetAlpha, SaveLayer), since the
// placed image is not dimmed (#221).
func (c *Canvas) raster(b gfx.Rect, draw func(s *gfx.Surface)) {
	w, h := c.Size()
	x0, y0 := math.Max(0, math.Floor(b.X)), math.Max(0, math.Floor(b.Y))
	x1, y1 := math.Min(float64(w), math.Ceil(b.X+b.W)), math.Min(float64(h), math.Ceil(b.Y+b.H))
	if x1 <= x0 || y1 <= y0 {
		return
	}
	s := gfx.NewSurface(int(x1-x0), int(y1-y0))
	s.SetTransform(c.st.xf.Then(gfx.Translate(-x0, -y0)))
	s.SetAlpha(clamp01(c.st.alpha))
	draw(s)
	c.placeDevice(s, x0, y0)
}

// placeDevice puts s on the page with its top left at device (x, y).
func (c *Canvas) placeDevice(s *gfx.Surface, x, y float64) {
	img, err := c.w.Image(s)
	if err != nil {
		return
	}
	d := c.deviceToPage()
	p := d.Apply(gfx.Point{X: x, Y: y})
	c.drawImage(img, p.X, p.Y, float64(s.W)/c.res, float64(s.H)/c.res)
}

// drawImage places an image at page points. Images keep their own
// alpha; a dimmed layer does not dim them.
func (c *Canvas) drawImage(img *pdf.Image, x, y, w, h float64) {
	c.page.DrawImage(img, x, y, w, h)
}

// DrawImage draws src into dst, given in user coordinates. Under a
// rotation it fills dst's bounding box.
//
// Images are embedded once per distinct content: drawing the same
// pixels again, from any surface, reuses the embedded image, and a
// surface changed since it was last drawn is embedded anew. The
// Document keeps no reference to src.
func (c *Canvas) DrawImage(src *gfx.Surface, dst gfx.Rect) {
	if src == nil {
		return
	}
	key, ok := keyOf(src)
	img := c.doc.images[key]
	if !ok || img == nil {
		var err error
		if img, err = c.w.Image(src); err != nil {
			return
		}
		if ok {
			c.doc.images[key] = img
		}
	}
	b := new(gfx.Path).Rect(dst).Transform(c.emit()).Bounds()
	c.drawImage(img, b.X, b.Y, b.W, b.H)
}

// DrawMask paints paint through a coverage mask at device pixel (x, y).
func (c *Canvas) DrawMask(m *gfx.Mask, x, y int, paint gfx.Paint) {
	if m == nil || m.W == 0 || m.H == 0 {
		return
	}
	col, ok := solid(paint)
	if !ok {
		col = gfx.RGB(0, 0, 0)
	}
	// The current alpha dims the mask as it does a solid fill (#221).
	col.A = c.color(col).A
	img := image.NewNRGBA(image.Rect(0, 0, m.W, m.H))
	for j := 0; j < m.H; j++ {
		for i := 0; i < m.W; i++ {
			var a uint32
			if m.LCD { // three coverages a pixel; a PDF has no subpixels
				p := m.Pix[j*m.Stride+3*i:][:3]
				a = (uint32(p[0]) + uint32(p[1]) + uint32(p[2]) + 1) / 3
			} else {
				a = uint32(m.Pix[j*m.Stride+i])
			}
			a = a * uint32(col.A) / 255
			img.Pix[j*img.Stride+4*i+0] = col.R
			img.Pix[j*img.Stride+4*i+1] = col.G
			img.Pix[j*img.Stride+4*i+2] = col.B
			img.Pix[j*img.Stride+4*i+3] = uint8(a)
		}
	}
	pi, err := c.w.Image(img)
	if err != nil {
		return
	}
	p := c.deviceToPage().Apply(gfx.Point{X: float64(x + m.X), Y: float64(y + m.Y)})
	c.drawImage(pi, p.X, p.Y, float64(m.W)/c.res, float64(m.H)/c.res)
}

// DrawShadow draws p's shadow with the arguments of gfx.Surface.DrawShadow
// (offset and blur in the current coordinates, colour col). A PDF has no
// blur, so the shadow is rasterized at the canvas's Resolution and placed
// as an image.
func (c *Canvas) DrawShadow(p *gfx.Path, offset gfx.Point, blur float64, col gfx.Color) {
	b := p.Clone().Transform(c.st.xf).Bounds()
	k := 3*blur + 2
	b = gfx.Rect{X: b.X + math.Min(0, offset.X) - k, Y: b.Y + math.Min(0, offset.Y) - k,
		W: b.W + math.Abs(offset.X) + 2*k, H: b.H + math.Abs(offset.Y) + 2*k}
	c.raster(b, func(s *gfx.Surface) { s.DrawShadow(p, offset, blur, col) })
}

// DrawGlyphs draws a run as PDF text in an embedded subset of its font
// (text.GlyphDrawer). A font that is not embedded, for its license or its
// format, is drawn as vector paths under invisible text. Colour fonts,
// fonts without outlines and rotated or non-solid text return false and
// are drawn the usual way.
func (c *Canvas) DrawGlyphs(run text.Run, src string, x, y float64, paint gfx.Paint) bool {
	return c.drawGlyphs(run, glyphTexts(run, src), x, y, paint)
}

// drawGlyphs is DrawGlyphs with the text of each glyph worked out:
// texts[i] is the ToUnicode text glyph i carries (see glyphTexts).
func (c *Canvas) drawGlyphs(run text.Run, texts []string, x, y float64, paint gfx.Paint) bool {
	if len(run.Glyphs) == 0 {
		return true
	}
	m := c.emit()
	if m.B != 0 || m.C != 0 || m.A <= 0 || m.D <= 0 {
		return false
	}
	col, ok := solid(paint)
	if !ok {
		return false
	}
	// Split the run by font: fallback fonts (emoji, other scripts) give
	// one run glyphs from several. Fonts PDF cannot embed as text
	// (colour fonts) are drawn the usual way, as images. The texts were
	// worked out from the whole run, so each piece takes its share and
	// no source character is lost or repeated, whatever order the
	// clusters come in across fonts.
	mixed := false
	for _, g := range run.Glyphs {
		if g.Font != run.Glyphs[0].Font {
			mixed = true
			break
		}
	}
	if mixed {
		for i := 0; i < len(run.Glyphs); {
			j := i + 1
			for j < len(run.Glyphs) && run.Glyphs[j].Font == run.Glyphs[i].Font {
				j++
			}
			sub := run
			sub.Glyphs = run.Glyphs[i:j]
			if !c.drawGlyphs(sub, texts[i:j], x, y, paint) {
				c.text.DrawRun(c, sub, x, y, paint) // offers it here again, then rasterizes
			}
			i = j
		}
		return true
	}
	tf := run.Glyphs[0].Font
	pf := c.doc.font(tf)
	if pf == nil && !c.doc.paths[tf.Sfnt()] {
		return false
	}
	if m.A != m.D {
		// Stretched: the page is, and the rest is as for other text.
		c.page.Save()
		defer c.page.Restore()
		k := m.A / m.D
		c.page.Transform(pdf.Matrix{k, 0, 0, 1, 0, 0})
		m.A, m.E = m.D, m.E/k
	}
	if pf == nil {
		return c.drawGlyphPaths(run, texts, x, y, col, m)
	}
	upem := float64(tf.Sfnt().UnitsPerEm())
	k := upem / run.Size // pixels to font units
	slant := tf.SyntheticSlant()
	gs := make([]pdf.Glyph, len(run.Glyphs))
	pen := 0.0
	for i, g := range run.Glyphs {
		gs[i] = pdf.Glyph{ID: g.ID, XAdvance: g.Advance * k, XOffset: (g.X - pen) * k, YOffset: -g.Y * k, Text: texts[i]}
		// The shear below is about the run's baseline, the Renderer's
		// about each glyph's own.
		gs[i].XOffset -= slant * gs[i].YOffset
		pen += g.Advance
	}
	o := m.Apply(gfx.Point{X: x, Y: y})
	c.page.SetFillColor(c.color(col))
	if slant != 0 {
		// A synthetic italic: the upright font, sheared about the
		// baseline (y points down).
		c.page.Save()
		defer c.page.Restore()
		c.page.Transform(pdf.Matrix{1, 0, -slant, 1, slant * o.Y, 0})
	}
	c.page.Glyphs(pf, run.Size*m.A, o.X, o.Y, gs)
	return true
}

// drawGlyphPaths draws a run of one font that doc/pdf does not embed as
// vector paths, filled with col, and writes its text over them in the
// blank font, whose glyphs draw nothing: the page looks as it would with
// the font embedded, and copy, search and screen readers get the text,
// at the glyphs' places (#320). The file holds each glyph's outline once
// (#301). It returns false, so that the run is drawn the usual way, only
// if the blank font cannot be embedded. m is the transform to the page.
func (c *Canvas) drawGlyphPaths(run text.Run, texts []string, x, y float64, col gfx.Color, m gfx.Affine) bool {
	bf := c.doc.textFont()
	if bf == nil {
		return false
	}
	sf := run.Glyphs[0].Font.Sfnt()
	if col.A != 0 {
		at := make([]pdfglyph.Glyph, len(run.Glyphs))
		for i, g := range run.Glyphs {
			p := m.Apply(gfx.Point{X: x + g.X, Y: y + g.Y})
			at[i] = pdfglyph.Glyph{ID: g.ID, X: p.X, Y: p.Y}
		}
		c.page.SetFillColor(c.color(col))
		pdfglyph.Draw(c.page, sf, run.Size*m.A, at)
	}
	k := blankUnitsPerEm / run.Size // pixels to the blank font's units
	em := float64(blankUnitsPerEm) / float64(sf.UnitsPerEm())
	gs := make([]pdf.Glyph, len(run.Glyphs))
	pen := 0.0
	for i, g := range run.Glyphs {
		// The blank glyph as wide as the font's own, so that the text is
		// laid out for a viewer as if the font were embedded.
		w := min(int(math.Round(float64(sf.AdvanceWidth(g.ID))*em)), blankMaxAdvance)
		gs[i] = pdf.Glyph{ID: sfnt.GlyphID(max(w, 0)), XAdvance: g.Advance * k, XOffset: (g.X - pen) * k, YOffset: -g.Y * k, Text: texts[i]}
		pen += g.Advance
	}
	o := m.Apply(gfx.Point{X: x, Y: y})
	c.page.Glyphs(bf, run.Size*m.A, o.X, o.Y, gs)
	return true
}

// glyphTexts returns the text each glyph of run stands for, indexed
// like run.Glyphs. A cluster's text is src from the cluster's offset to
// the next larger distinct cluster of the whole run, or to run.End (the
// end of src when run.End is 0 or past it). It goes on the first glyph
// of the cluster in glyph order; the cluster's other glyphs get "".
// Working from the whole run, not from one font's piece of it, covers
// every byte of src[min cluster:run.End] exactly once in left-to-right,
// right-to-left and interleaved runs. With src "" every text is "".
func glyphTexts(run text.Run, src string) []string {
	out := make([]string, len(run.Glyphs))
	if src == "" || len(run.Glyphs) == 0 {
		return out
	}
	cl := make([]int, 0, len(run.Glyphs))
	for _, g := range run.Glyphs {
		cl = append(cl, g.Cluster)
	}
	sort.Ints(cl)
	end := run.End
	if end <= 0 || end > len(src) {
		end = len(src)
	}
	span := map[int]string{}
	for i, v := range cl {
		if i+1 < len(cl) && cl[i+1] == v {
			continue // only the last copy of v; the next element is larger
		}
		next := end
		if i+1 < len(cl) {
			next = cl[i+1]
		}
		if v >= 0 && v <= next && next <= len(src) {
			span[v] = src[v:next]
		}
	}
	seen := map[int]bool{}
	for i, g := range run.Glyphs {
		if !seen[g.Cluster] {
			seen[g.Cluster] = true
			out[i] = span[g.Cluster]
		}
	}
	return out
}

var (
	_ gfx.Canvas       = (*Canvas)(nil)
	_ text.GlyphDrawer = (*Canvas)(nil)
)
