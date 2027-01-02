package widget

import (
	"image"
	"math"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// Painter draws widgets. Coordinates are logical pixels in the widget's
// own space; the canvas transform carries the window scale and the
// widget's position, so strokes and text land on device pixels as the
// rasterizer and text renderer decide.
//
// The Root makes the Painter and hands it to Paint; widgets do not make
// their own.
type Painter struct {
	// Canvas is what the widget draws on, Text the renderer for text,
	// Theme the widget's theme (Base.Theme) and Scale the window's
	// scale, device pixels per logical pixel.
	Canvas gfx.Canvas
	Text   *text.Renderer
	Theme  *Theme
	Scale  float64
	path   gfx.Path

	shadows *shadowCache
	dir     Direction // of the widget being painted; see Direction
	links   linkColors
}

// Direction returns the layout direction of the widget being painted,
// DirLTR or DirRTL (Base.Direction), so an Icon or a PaintRow callback
// can pick a right-to-left variant. A Painter made outside a Root's
// paint reports DirLTR.
func (p *Painter) Direction() Direction {
	if p.dir == DirRTL {
		return DirRTL
	}
	return DirLTR
}

// view returns the part of the plane, in the painter's coordinates as they
// are now, that what is drawn can show in: the box around the clip. A scroll
// repaints only the strip that came into view, and a widget with many parts
// need not lay out or draw those outside of it. It is everything for a
// canvas that doesn't tell its clip, such as a PDF page, or is turned.
func (p *Painter) view() gfx.Rect {
	all := gfx.Rect{X: -1e15, Y: -1e15, W: 2e15, H: 2e15}
	c, ok := p.Canvas.(interface{ Clip() image.Rectangle })
	m := p.Canvas.Transform()
	if !ok || m.B != 0 || m.C != 0 || m.A <= 0 || m.D <= 0 {
		return all
	}
	r := c.Clip()
	return gfx.Rect{X: (float64(r.Min.X) - m.E) / m.A, Y: (float64(r.Min.Y) - m.F) / m.D, W: float64(r.Dx()) / m.A, H: float64(r.Dy()) / m.D}
}

// within reports whether all of a is inside b.
func within(a, b gfx.Rect) bool {
	return a.X >= b.X && a.Y >= b.Y && a.X+a.W <= b.X+b.W && a.Y+a.H <= b.Y+b.H
}

// insideRound reports whether all of a is inside r with corners of radius
// rad, and beside or between them.
func insideRound(a, r gfx.Rect, rad float64) bool {
	return within(a, gfx.Rect{X: r.X + rad, Y: r.Y, W: r.W - 2*rad, H: r.H}) || within(a, gfx.Rect{X: r.X, Y: r.Y + rad, W: r.W, H: r.H - 2*rad})
}

// touches reports whether r, or what is drawn up to margin outside of it,
// reaches into view.
func touches(view, r gfx.Rect, margin float64) bool {
	return r.X-margin < view.X+view.W && view.X < r.X+r.W+margin &&
		r.Y-margin < view.Y+view.H && view.Y < r.Y+r.H+margin
}

// Save and Restore push and pop the transform and clip.
func (p *Painter) Save() { p.Canvas.Save() }

// Restore pops the canvas state that Save pushed.
func (p *Painter) Restore() { p.Canvas.Restore() }

// Translate moves the origin.
func (p *Painter) Translate(x, y float64) { p.Canvas.Translate(x, y) }

// Clip narrows drawing to r.
func (p *Painter) Clip(r gfx.Rect) { p.Canvas.ClipRect(r) }

// Fill fills r.
func (p *Painter) Fill(r gfx.Rect, c gfx.Color) { p.Canvas.FillRect(r, c) }

// FillRound fills r with corners of radius rad.
func (p *Painter) FillRound(r gfx.Rect, rad float64, c gfx.Color) {
	if c.A == 0 || r.Empty() {
		return
	}
	if rad <= 0 {
		p.Canvas.FillRect(r, c)
		return
	}
	rad = min(rad, r.W/2, r.H/2)
	view := p.view()
	px := 1 / max(p.Scale, 1e-3) // antialiasing
	if !touches(view, r, px) {
		return
	}
	if insideRound(view.Inset(-px), r, rad) {
		p.Canvas.FillRect(view, c) // the corners are elsewhere
		return
	}
	p.path.Reset()
	p.path.RoundRect(r, rad)
	p.Canvas.Fill(&p.path, c)
}

// FillRoundPaint is FillRound with any paint, such as a gradient.
func (p *Painter) FillRoundPaint(r gfx.Rect, rad float64, paint gfx.Paint) {
	if r.Empty() {
		return
	}
	p.path.Reset()
	if rad > 0 {
		p.path.RoundRect(r, min(rad, r.W/2, r.H/2))
	} else {
		p.path.Rect(r)
	}
	p.Canvas.Fill(&p.path, paint)
}

// Checkerboard fills r, with corners of radius rad, with grey and white
// squares of size cell: the backdrop that shows a colour's transparency.
func (p *Painter) Checkerboard(r gfx.Rect, rad, cell float64) {
	if r.Empty() || cell <= 0 {
		return
	}
	p.Save()
	p.path.Reset()
	p.path.RoundRect(r, max(0, min(rad, r.W/2, r.H/2)))
	p.Canvas.ClipPath(&p.path)
	p.Canvas.FillRect(r, gfx.RGB(255, 255, 255))
	grey := gfx.RGB(204, 204, 204)
	for y, row := r.Y, 0; y < r.Y+r.H; y, row = y+cell, row+1 {
		for x, col := r.X, 0; x < r.X+r.W; x, col = x+cell, col+1 {
			if (row+col)%2 == 1 {
				p.Canvas.FillRect(gfx.Rect{X: x, Y: y, W: cell, H: cell}, grey)
			}
		}
	}
	p.Restore()
}

// StrokeRound outlines r with a line of width w drawn inside it, so a
// 1-pixel border is crisp at integer coordinates.
func (p *Painter) StrokeRound(r gfx.Rect, rad, w float64, c gfx.Color) {
	if c.A == 0 || r.Empty() || w <= 0 {
		return
	}
	// Nothing of it shows in a part of the window that lies inside it: the
	// frame around a list, when a strip of the rows is painted.
	view := p.view()
	px := 1 / max(p.Scale, 1e-3) // antialiasing
	if !touches(view, r, px) || insideRound(view.Inset(-px), r.Inset(w), max(rad-w, 0)) {
		return
	}
	in := r.Inset(w / 2)
	p.path.Reset()
	if rad > 0 {
		p.path.RoundRect(in, max(0, min(rad-w/2, in.W/2, in.H/2)))
	} else {
		p.path.Rect(in)
	}
	p.Canvas.Stroke(&p.path, gfx.StrokeStyle{Width: w}, c)
}

// Line draws a line segment.
func (p *Painter) Line(x0, y0, x1, y1, w float64, c gfx.Color) {
	p.path.Reset()
	p.path.MoveTo(x0, y0).LineTo(x1, y1)
	p.Canvas.Stroke(&p.path, gfx.StrokeStyle{Width: w}, c)
}

// Polyline strokes connected points with round joins and caps.
func (p *Painter) Polyline(pts []gfx.Point, w float64, c gfx.Color) {
	if len(pts) < 2 {
		return
	}
	p.path.Reset()
	p.path.MoveTo(pts[0].X, pts[0].Y)
	for _, q := range pts[1:] {
		p.path.LineTo(q.X, q.Y)
	}
	p.Canvas.Stroke(&p.path, gfx.StrokeStyle{Width: w, Join: gfx.RoundJoin, Cap: gfx.RoundCap}, c)
}

// FillCircle fills a circle.
func (p *Painter) FillCircle(cx, cy, r float64, c gfx.Color) {
	p.path.Reset()
	p.path.Circle(cx, cy, r)
	p.Canvas.Fill(&p.path, c)
}

// StrokeCircle outlines a circle with the line inside radius r.
func (p *Painter) StrokeCircle(cx, cy, r, w float64, c gfx.Color) {
	p.path.Reset()
	p.path.Circle(cx, cy, r-w/2)
	p.Canvas.Stroke(&p.path, gfx.StrokeStyle{Width: w}, c)
}

// Shadow draws a soft drop shadow under a rounded rectangle: a Gaussian
// blur (σ = blur/2, as for CSS box-shadow) of the shape, dropped by a
// third of the blur. Blurred masks are cached by size, so a menu or
// dialog that repaints does not blur again.
func (p *Painter) Shadow(r gfx.Rect, rad, blur float64, c gfx.Color) {
	if blur <= 0 || c.A == 0 || r.Empty() {
		return
	}
	m := p.Canvas.Transform()
	if m.B != 0 || m.C != 0 {
		// Rotated or skewed: draw it directly.
		p.path.Reset()
		p.path.RoundRect(r, min(rad, r.W/2, r.H/2))
		p.Canvas.DrawShadow(&p.path, gfx.Pt(0, blur/3*m.D), blur*math.Sqrt(math.Abs(m.Det())), c)
		return
	}
	o := m.Apply(gfx.Pt(r.X, r.Y))
	w, h := int(math.Round(r.W*m.A)), int(math.Round(r.H*m.D))
	k := shadowKey{w: w, h: h, rad: int(math.Round(rad * m.A * 4)), blur: int(math.Round(blur * m.A * 4))}
	x, y := int(math.Round(o.X)), int(math.Round(o.Y+blur/3*m.D))
	if _, ok := p.Canvas.(window.FrameCanvas); ok {
		// The graphics card blurs, and keeps, shadows itself.
		p.path.Reset()
		p.path.RoundRect(gfx.Rect{X: float64(x), Y: float64(y), W: float64(w), H: float64(h)}, min(float64(k.rad)/4, float64(w)/2, float64(h)/2))
		p.Canvas.SetTransform(gfx.Identity)
		p.Canvas.DrawShadow(&p.path, gfx.Point{}, float64(k.blur)/4, c)
		p.Canvas.SetTransform(m)
		return
	}
	mask := p.shadows.get(k)
	if mask == nil {
		var path gfx.Path
		path.RoundRect(gfx.Rect{W: float64(w), H: float64(h)}, min(float64(k.rad)/4, float64(w)/2, float64(h)/2))
		mask = gfx.BlurMask(gfx.RasterizeMask(&path, gfx.Identity, 0), float64(k.blur)/8)
		p.shadows.put(k, mask)
	}
	p.Canvas.DrawMask(mask, x, y, c)
}

// shadowBounds returns what Shadow(r, rad, blur, c) may draw on at the
// given device scale, for damage and culling.
func shadowBounds(r gfx.Rect, blur, scale float64) gfx.Rect {
	// The blur spreads no further than three standard deviations (blur/2,
	// kept in quarter pixels as above); one more pixel covers the rounding
	// of the mask's place and size.
	m := (math.Ceil(3*math.Round(blur*scale*4)/8) + 1) / scale
	return gfx.Rect{X: r.X - m, Y: r.Y + blur/3 - m, W: r.W + 2*m, H: r.H + 2*m}
}

// shadowCache keeps blurred shadow masks by device size.
type shadowCache struct {
	m map[shadowKey]*gfx.Mask
}

type shadowKey struct{ w, h, rad, blur int } // rad and blur in quarter pixels

func (c *shadowCache) get(k shadowKey) *gfx.Mask {
	if c == nil {
		return nil
	}
	return c.m[k]
}

func (c *shadowCache) put(k shadowKey, m *gfx.Mask) {
	if c == nil {
		return
	}
	if c.m == nil || len(c.m) >= 16 {
		c.m = map[shadowKey]*gfx.Mask{}
	}
	c.m[k] = m
}

// DrawLayout draws laid-out text with its top left at (x, y).
func (p *Painter) DrawLayout(l *text.Layout, x, y float64, c gfx.Color) {
	p.Text.DrawLayout(p.Canvas, l, x, y, c)
}

// DrawText draws one line of text with its top left at (x, y).
func (p *Painter) DrawText(f *text.Face, s string, x, y float64, c gfx.Color) {
	if s == "" {
		return
	}
	l := f.Layout(s, text.Options{Align: text.AlignLeft})
	p.Text.DrawLayout(p.Canvas, l, x, y, c)
}

// FocusRing draws the keyboard focus indicator around r.
func (p *Painter) FocusRing(r gfx.Rect, rad float64) {
	t := p.Theme
	w := t.FocusWidth
	p.StrokeRound(gfx.Rect{X: r.X - w, Y: r.Y - w, W: r.W + 2*w, H: r.H + 2*w}, rad+w, w, t.Accent.WithAlpha(170))
}

// Check draws a check mark inside the square r.
func (p *Painter) Check(r gfx.Rect, w float64, c gfx.Color) {
	p.Polyline([]gfx.Point{
		{X: r.X + r.W*0.22, Y: r.Y + r.H*0.52},
		{X: r.X + r.W*0.42, Y: r.Y + r.H*0.72},
		{X: r.X + r.W*0.78, Y: r.Y + r.H*0.30},
	}, w, c)
}

// Chevron draws a small arrow head pointing in dir (0 right, 1 down, 2
// left, 3 up) centered at (cx, cy).
func (p *Painter) Chevron(cx, cy, size float64, dir int, w float64, c gfx.Color) {
	h := size / 2
	pts := []gfx.Point{{X: -h / 2, Y: -h}, {X: h / 2, Y: 0}, {X: -h / 2, Y: h}}
	for i := range pts {
		x, y := pts[i].X, pts[i].Y
		for k := 0; k < dir; k++ {
			x, y = -y, x
		}
		pts[i] = gfx.Point{X: cx + x, Y: cy + y}
	}
	p.Polyline(pts, w, c)
}

// Mix returns a blended toward b by t, channel by channel including
// alpha. t is clamped to [0, 1]: 0 gives a, 1 gives b.
func Mix(a, b gfx.Color, t float64) gfx.Color {
	t = clamp(t, 0, 1)
	m := func(x, y uint8) uint8 { return uint8(math.Round(float64(x) + (float64(y)-float64(x))*t)) }
	return gfx.Color{R: m(a.R, b.R), G: m(a.G, b.G), B: m(a.B, b.B), A: m(a.A, b.A)}
}
