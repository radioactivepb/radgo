package widget

import (
	"image"
	"math"

	"git.radon.win/radon/radui-go/gfx"
)

// Partial repaints and radlib's rasterizer
//
// A partial repaint must give exactly the pixels a full repaint gives.
// radlib's image/gfx (v0.5.0) rasterizes a shape over the part of its
// bounds inside the clip, and the coverage it computes depends a little
// on where that box starts and ends horizontally: edges left of the box
// are pinned to its first column, edges that cross its right side are
// split there, and coverage is summed along each row in float32. The
// result is the same in exact arithmetic but can differ in the last
// bit, and a pixel whose coverage lands on a rounding boundary (127.5 of
// 255 is common for anti-aliased edges at fractional device positions)
// comes out one colour level off. So a repaint whose clip cut a button
// left faint seams along its top and bottom edges. Rows are rasterized
// independently, so cuts across rows are safe.
//
// stripCanvas makes the cuts the same in every paint: each shape is
// drawn once per column of stripLogical logical pixels (rounded to
// device pixels) that it touches,
// clipped to that column, and partial repaints cover whole columns
// (stripAlign). A shape is then rasterized over the same boxes whether
// the window is repainted whole or in part. Glyphs and other masks are
// copied per pixel and need no splitting. This is a workaround: once
// radlib rasterizes over a box that does not depend on the clip, it can
// go. See DECISIONS.md, 2026-12-10.

// stripLogical is the width of the columns in logical pixels. Narrower
// columns make partial repaints smaller and full ones slower: each
// column rasterizes the shapes across it again, edges to its left
// included (about 20% on a full repaint at 32, against none at all).
const stripLogical = 32

// stripWidth returns the width of the columns in device pixels at scale.
func stripWidth(scale float64) int {
	if !(scale > 0) || scale > 64 {
		return stripLogical
	}
	return max(1, int(stripLogical*scale+0.5))
}

// stripAlign grows r (logical units) to whole columns of
// stripWidth(scale) device pixels, within full.
func stripAlign(r, full gfx.Rect, scale float64) gfx.Rect {
	if r.Empty() || !(scale > 0) {
		return r
	}
	g := float64(stripWidth(scale))
	x0 := math.Floor(math.Round(r.X*scale)/g) * g
	x1 := math.Ceil(math.Round((r.X+r.W)*scale)/g) * g
	r.X, r.W = x0/scale, (x1-x0)/scale
	return r.Intersect(full)
}

// stripCanvas draws on a Surface, splitting each rasterized shape into
// columns of stripWidth device pixels (see above).
type stripCanvas struct {
	*gfx.Surface
	g int // column width in device pixels (stripWidth)
}

// each runs draw once per column that the device box b meets within the
// clip, with the clip narrowed to that column.
func (c stripCanvas) each(b image.Rectangle, draw func()) {
	b = b.Intersect(c.Clip())
	if b.Empty() {
		return
	}
	g := c.g
	x := b.Min.X - ((b.Min.X%g)+g)%g // floor to a column edge, also below 0
	m := c.Transform()
	for ; x < b.Max.X; x += g {
		c.Save()
		c.SetTransform(gfx.Identity)
		c.Surface.ClipRect(gfx.Rect{X: float64(x), Y: float64(b.Min.Y), W: float64(g), H: float64(b.Dy())})
		c.SetTransform(m)
		draw()
		c.Restore()
	}
}

// box returns the device box of r grown by reach (user units) under the
// current transform, plus a pixel for rounding. Bounds that are not
// finite give the whole clip.
func (c stripCanvas) box(r gfx.Rect, reach float64) image.Rectangle {
	r = gfx.Rect{X: r.X - reach, Y: r.Y - reach, W: r.W + 2*reach, H: r.H + 2*reach}
	m := c.Transform()
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, p := range [4]gfx.Point{{X: r.X, Y: r.Y}, {X: r.X + r.W, Y: r.Y}, {X: r.X, Y: r.Y + r.H}, {X: r.X + r.W, Y: r.Y + r.H}} {
		q := m.Apply(p)
		x0, y0 = math.Min(x0, q.X), math.Min(y0, q.Y)
		x1, y1 = math.Max(x1, q.X), math.Max(y1, q.Y)
	}
	clip := c.Clip()
	if math.IsNaN(x0+y0+x1+y1) || math.IsInf(x0+y0+x1+y1, 0) {
		return clip
	}
	// Clamp to the clip before converting, so huge values cannot wrap.
	cl := func(v float64, lo, hi int) int {
		return int(math.Max(float64(lo)-1, math.Min(float64(hi)+1, v)))
	}
	return image.Rect(cl(math.Floor(x0)-1, clip.Min.X, clip.Max.X), cl(math.Floor(y0)-1, clip.Min.Y, clip.Max.Y),
		cl(math.Ceil(x1)+1, clip.Min.X, clip.Max.X), cl(math.Ceil(y1)+1, clip.Min.Y, clip.Max.Y))
}

// Fill fills p column by column.
func (c stripCanvas) Fill(p *gfx.Path, paint gfx.Paint) {
	if p == nil || p.Empty() {
		return
	}
	c.each(c.box(p.Bounds(), 0), func() { c.Surface.Fill(p, paint) })
}

// Stroke strokes p column by column.
func (c stripCanvas) Stroke(p *gfx.Path, st gfx.StrokeStyle, paint gfx.Paint) {
	if p == nil || p.Empty() {
		return
	}
	// How far the outline can reach past the path: half the width, a
	// square cap's corner (√2 of that), or a miter up to its limit.
	w := st.Width
	if !(w > 0) {
		w = 1
	}
	reach := w
	if st.Join == gfx.MiterJoin {
		ml := st.MiterLimit
		if !(ml > 0) {
			ml = 10
		}
		reach = max(reach, w/2*ml)
	}
	c.each(c.box(p.Bounds(), reach), func() { c.Surface.Stroke(p, st, paint) })
}

// FillRect fills r column by column.
func (c stripCanvas) FillRect(r gfx.Rect, paint gfx.Paint) {
	if r.Empty() {
		return
	}
	if _, ok := paint.(gfx.Color); ok {
		// A colour on whole device pixels is filled per pixel, without
		// the rasterizer: no need to split.
		m := c.Transform()
		p0, p1 := m.Apply(gfx.Pt(r.X, r.Y)), m.Apply(gfx.Pt(r.X+r.W, r.Y+r.H))
		if m.B == 0 && m.C == 0 && m.A > 0 && m.D > 0 && isWhole(p0.X) && isWhole(p0.Y) && isWhole(p1.X) && isWhole(p1.Y) {
			c.Surface.FillRect(r, paint)
			return
		}
	}
	c.each(c.box(r, 0), func() { c.Surface.FillRect(r, paint) })
}

// DrawImage draws src column by column.
func (c stripCanvas) DrawImage(src *gfx.Surface, dst gfx.Rect) {
	c.each(c.box(dst, 0), func() { c.Surface.DrawImage(src, dst) })
}

// DrawShadow is split like the rest; the blur also sums down columns
// over a box that follows the clip's rows, so a repaint whose top or
// bottom cuts a shadow drawn this way may still differ. Painter.Shadow
// draws cached masks instead, and uses this only when rotated.
func (c stripCanvas) DrawShadow(p *gfx.Path, offset gfx.Point, blur float64, col gfx.Color) {
	if p == nil || p.Empty() {
		return
	}
	reach := 3*blur + math.Abs(offset.X) + math.Abs(offset.Y) + 2 // device pixels
	b := c.box(p.Bounds(), 0)
	b = image.Rect(b.Min.X-int(reach), b.Min.Y-int(reach), b.Max.X+int(reach), b.Max.Y+int(reach))
	c.each(b, func() { c.Surface.DrawShadow(p, offset, blur, col) })
}

// ClipRect, ClipPath and the rest pass through. ClipPath is not split
// (a clip is state, not a draw), so a partial repaint whose edge cuts a
// path clip (a colour swatch's checkerboard, a colour emoji) may still
// differ from a full one by a level until radlib's rasterizer is fixed.

func isWhole(v float64) bool { return v == math.Trunc(v) }
