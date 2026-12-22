package svg

import (
	"image"
	"math"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	fg "git.radon.win/radon/radgo/radlib/image/gfx/filtergraph"
)

// Rasterize renders the document into a new w by h surface, scaling
// the image to fill it.
func (d *Document) Rasterize(w, h int) *gfx.Surface {
	s := gfx.NewSurface(w, h)
	if d.Width > 0 && d.Height > 0 {
		s.Scale(float64(w)/d.Width, float64(h)/d.Height)
	}
	d.Render(s)
	return s
}

// Render draws the document onto a canvas, in the canvas's current
// transform, with the document's Width by Height px at the origin.
// Clip paths, masks and filters need offscreen pixels; on a canvas that
// is not a *gfx.Surface they are rendered into a surface of the
// canvas's size and drawn as an image.
func (d *Document) Render(cv gfx.Canvas) {
	d.render(cv)
}

// render is Render, returning the renderer so that tests can read its
// work count.
func (d *Document) render(cv gfx.Canvas) *renderer {
	w, h := cv.Size()
	r := newRenderer(w, h)
	r.renderGroup(cv, d.Root)
	return r
}

// RenderNode draws one node of a tree, in the canvas's current
// transform (which stands for the node's parent coordinates).
func RenderNode(cv gfx.Canvas, n Node) {
	w, h := cv.Size()
	newRenderer(w, h).renderNode(cv, n)
}

// renderBudget is how many offscreen pixels one rendering may use, as a
// multiple of the canvas's pixels (at least maxOffscreen): masks,
// clip paths, patterns and filters each render offscreen, and nested
// references multiply. Past it, offscreen content is left out.
const (
	renderBudget = 32
	maxOffscreen = 1 << 24
)

// Filter limits: maxFilterWork bounds the work of all filters in one
// rendering, in filtergraph's units (about one per pixel per pass), a
// few seconds; a filtered group works on at most maxFilterPixels
// pixels (past that it is filtered at a lower resolution), reaching
// filterMargin pixels past the canvas; feImage content nests at most
// maxFeImageDepth deep.
const (
	maxFilterWork   = 1 << 31
	maxFilterPixels = 1 << 24
	filterMargin    = 256
	maxFeImageDepth = 4
)

// A renderer holds the state of one rendering: the offscreen budget and
// the masks, clip paths, pattern tiles and images already rendered, so
// that a shared reference is rendered once.
type renderer struct {
	budget int64
	// live counts the pixels of the opacity and blend layers open now;
	// liveMax bounds it.
	live, liveMax int64
	masks         map[effectKey]*gfx.Surface
	clips         map[effectKey]*gfx.Surface
	tiles         map[effectKey]tileEntry
	images        map[any]*gfx.Surface // by *loaded, else by *Image
	free          map[[2]int][][]byte  // released pixel buffers by size
	// clipping holds the simple clip paths in force, by device
	// transform.
	clipping map[effectKey]bool
	// filterWork bounds the work of all filters in one rendering;
	// filterSpent counts it.
	filterWork, filterSpent int64
	// filterLive counts the pixels of filter buffers alive now, across
	// nested feImage renderings.
	filterLive int64
	// feDepth counts the feImage renderings in progress.
	feDepth int
	// nodes counts the groups, paths and images rendered, including
	// each time a reference is rendered again. Tests bound it so that
	// nested references cannot multiply work unnoticed.
	nodes int
}

// effectKey identifies an offscreen rendering of a mask, clip path or
// pattern tile: the same element in the same device transform and size
// gives the same pixels.
type effectKey struct {
	node any
	m    gfx.Affine
	w, h int
}

type tileEntry struct {
	s  *gfx.Surface
	tm gfx.Affine
}

func newRenderer(w, h int) *renderer {
	b := int64(w) * int64(h) * renderBudget
	if b < maxOffscreen {
		b = maxOffscreen
	}
	live := int64(w) * int64(h) * 16
	if live < 1<<24 {
		live = 1 << 24
	}
	return &renderer{budget: b, liveMax: live, filterWork: maxFilterWork, masks: map[effectKey]*gfx.Surface{}, clips: map[effectKey]*gfx.Surface{}, tiles: map[effectKey]tileEntry{}, images: map[any]*gfx.Surface{}, free: map[[2]int][][]byte{}, clipping: map[effectKey]bool{}}
}

// alloc returns a new offscreen surface, or nil past the budget.
func (r *renderer) alloc(w, h int) *gfx.Surface {
	n := int64(w) * int64(h)
	if n > r.budget {
		r.budget = 0
		return nil
	}
	r.budget -= n
	if pool := r.free[[2]int{w, h}]; len(pool) > 0 {
		pix := pool[len(pool)-1]
		r.free[[2]int{w, h}] = pool[:len(pool)-1]
		clear(pix)
		return gfx.NewSurfaceFrom(pix, w, h, w*4)
	}
	return gfx.NewSurface(w, h)
}

// release returns a surface that is no longer needed, for reuse.
func (r *renderer) release(s *gfx.Surface) {
	if s != nil && s.Stride == s.W*4 {
		k := [2]int{s.W, s.H}
		r.free[k] = append(r.free[k], s.Pix)
	}
}

func (r *renderer) renderNode(cv gfx.Canvas, n Node) {
	switch n := n.(type) {
	case *Group:
		r.renderGroup(cv, n)
	case *Path:
		r.renderPath(cv, n)
	case *Image:
		r.renderImage(cv, n)
	}
}

func (r *renderer) renderGroup(cv gfx.Canvas, g *Group) {
	r.nodes++
	g = collapse(g)
	cv.Save()
	defer cv.Restore()
	cv.Concat(g.Transform)
	if !g.needsLayer() {
		for _, ch := range g.Children {
			r.renderNode(cv, ch)
		}
		return
	}
	if g.Mask == nil && len(g.Filters) == 0 && simpleClip(g.ClipPath) {
		w, h := cv.Size()
		n := int64(w) * int64(h)
		if cp := g.ClipPath; cp != nil {
			// Clipping again to a clip path already in force changes
			// nothing; otherwise the clip's mask counts toward the
			// live-layer limit, past which the group is left out (never
			// drawn unclipped).
			m := cv.Transform()
			key := effectKey{cp, m, 0, 0}
			if !r.clipping[key] && r.live+n > r.liveMax {
				return
			}
			if !r.clipping[key] {
				r.clipping[key] = true
				r.live += n
				defer func() { delete(r.clipping, key); r.live -= n }()
				cv.Concat(cp.Transform)
				p := cp.Root.Children[0].(*Path)
				d := p.Data.Clone()
				d.Rule = p.Fill.Rule
				cv.ClipPath(d)
				cv.SetTransform(m)
			}
		}
		if g.Opacity >= 1 && g.BlendMode == gfx.SrcOver && !g.Isolate {
			// Only a clip: no layer needed.
			for _, ch := range g.Children {
				r.renderNode(cv, ch)
			}
			return
		}
		// Layers are as large as the canvas: past the live-layer limit,
		// the group is left out rather than drawn wrongly.
		if r.live+n > r.liveMax {
			return
		}
		r.live += n
		cv.SaveLayer(g.Opacity, g.BlendMode)
		for _, ch := range g.Children {
			r.renderNode(cv, ch)
		}
		cv.Restore()
		r.live -= n
		return
	}
	if len(g.Filters) > 0 {
		r.renderFiltered(cv, g)
		return
	}
	// Render offscreen, then clip and mask the pixels. The layer covers
	// only the device area the clip path and mask let through.
	w, h := cv.Size()
	if w <= 0 || h <= 0 {
		return
	}
	m := cv.Transform()
	area := image.Rect(0, 0, w, h)
	limit := func(rc gfx.Rect, t gfx.Affine) {
		d := transformRect(rc, t.Then(m))
		area = area.Intersect(image.Rect(int(math.Floor(d.X)), int(math.Floor(d.Y)), int(math.Ceil(d.X+d.W)), int(math.Ceil(d.Y+d.H))))
	}
	if g.Mask != nil {
		limit(g.Mask.Rect, gfx.Identity)
	}
	if g.ClipPath != nil {
		limit(groupBounds(g.ClipPath.Root), g.ClipPath.Transform)
	}
	if area.Empty() {
		return
	}
	lm := m.Then(gfx.Translate(-float64(area.Min.X), -float64(area.Min.Y)))
	layer := r.alloc(area.Dx(), area.Dy())
	if layer == nil {
		return
	}
	layer.SetTransform(lm)
	// Clip paths in force on the outer canvas are not in force on the
	// layer or on the clip and mask surfaces.
	clipping := r.clipping
	r.clipping = map[effectKey]bool{}
	for _, ch := range g.Children {
		r.renderNode(layer, ch)
	}
	if g.ClipPath != nil {
		r.applyClip(layer, g.ClipPath, lm)
	}
	if g.Mask != nil {
		r.applyMask(layer, g.Mask, lm)
	}
	r.clipping = clipping
	cv.SetTransform(gfx.Identity)
	cv.SaveLayer(g.Opacity, g.BlendMode)
	cv.DrawImage(layer, gfx.Rect{X: float64(area.Min.X), Y: float64(area.Min.Y), W: float64(area.Dx()), H: float64(area.Dy())})
	cv.Restore()
	r.release(layer)
}

// collapse merges a group that only has opacity into its single child
// group: an opacity layer holding one source-over layer is that layer
// with the opacities multiplied. Deeply nested opacity groups then need
// one layer, not one each.
func collapse(g *Group) *Group {
	for len(g.Children) == 1 && g.BlendMode == gfx.SrcOver && !g.Isolate && g.ClipPath == nil && g.Mask == nil && len(g.Filters) == 0 {
		ch, ok := g.Children[0].(*Group)
		if !ok || ch.BlendMode != gfx.SrcOver {
			break
		}
		m := *ch
		m.Transform = ch.Transform.Then(g.Transform)
		m.Opacity = ch.Opacity * g.Opacity
		g = &m
	}
	return g
}

// simpleClip reports whether a clip path is one path that the canvas
// can clip to directly.
func simpleClip(cp *ClipPath) bool {
	if cp == nil {
		return true
	}
	if cp.ClipPath != nil || len(cp.Root.Children) != 1 || cp.Root.Transform != gfx.Identity {
		return false
	}
	p, ok := cp.Root.Children[0].(*Path)
	return ok && p.Fill != nil && !p.Aliased
}

// coverage renders a group into an alpha mask of the canvas size.
func (r *renderer) coverage(g *Group, m gfx.Affine, w, h int) *gfx.Surface {
	s := r.alloc(w, h)
	if s == nil {
		return nil
	}
	s.SetTransform(m)
	r.renderGroup(s, g)
	return s
}

// applyClip multiplies a layer by a clip path's coverage.
func (r *renderer) applyClip(layer *gfx.Surface, cp *ClipPath, m gfx.Affine) {
	key := effectKey{cp, m, layer.W, layer.H}
	cov, ok := r.clips[key]
	if !ok {
		cov = r.coverage(cp.Root, cp.Transform.Then(m), layer.W, layer.H)
		if cov != nil && cp.ClipPath != nil {
			r.applyClip(cov, cp.ClipPath, m)
		}
		r.clips[key] = cov
	}
	if cov == nil {
		clear(layer.Pix) // over budget: clip everything
		return
	}
	multiplyAlpha(layer, cov)
}

// applyMask multiplies a layer by a mask's luminance or alpha.
func (r *renderer) applyMask(layer *gfx.Surface, mk *Mask, m gfx.Affine) {
	key := effectKey{mk, m, layer.W, layer.H}
	s, ok := r.masks[key]
	if !ok {
		s = r.maskSurface(mk, m, layer.W, layer.H)
		r.masks[key] = s
	}
	if s == nil {
		clear(layer.Pix) // over budget: mask everything
		return
	}
	multiplyAlpha(layer, s)
}

// maskSurface renders a mask into a surface whose alpha is the mask
// value.
func (r *renderer) maskSurface(mk *Mask, m gfx.Affine, w, h int) *gfx.Surface {
	s := r.alloc(w, h)
	if s == nil {
		return nil
	}
	s.SetTransform(m)
	s.ClipPath(gfx.NewPath().Rect(mk.Rect))
	r.renderGroup(s, mk.Root)
	if mk.Mask != nil {
		r.applyMask(s, mk.Mask, m)
	}
	if !mk.Alpha && mk.LinearRGB {
		for i := 0; i+3 < len(s.Pix); i += 4 {
			a := float64(s.Pix[i+3])
			if a == 0 {
				continue
			}
			lin := func(v byte) float64 { return srgbToLinear(float64(v) / a) }
			l := 0.2125*lin(s.Pix[i+2]) + 0.7154*lin(s.Pix[i+1]) + 0.0721*lin(s.Pix[i])
			s.Pix[i+3] = uint8(math.Min(255, math.Round(l*a)))
		}
	} else if !mk.Alpha {
		// Luminance of the unpremultiplied color times alpha equals the
		// luminance of the premultiplied color.
		for i := 0; i+3 < len(s.Pix); i += 4 {
			b, g, rr := float64(s.Pix[i]), float64(s.Pix[i+1]), float64(s.Pix[i+2])
			l := 0.2125*rr + 0.7154*g + 0.0721*b
			s.Pix[i+3] = uint8(math.Min(255, math.Round(l)))
		}
	}
	return s
}

// multiplyAlpha scales every pixel of dst by the alpha of mask.
func multiplyAlpha(dst, mask *gfx.Surface) {
	for y := 0; y < dst.H; y++ {
		d := dst.Pix[y*dst.Stride : y*dst.Stride+dst.W*4]
		mrow := mask.Pix[y*mask.Stride : y*mask.Stride+mask.W*4]
		for x := 0; x < dst.W; x++ {
			a := uint32(mrow[x*4+3])
			if a == 255 {
				continue
			}
			for k := 0; k < 4; k++ {
				d[x*4+k] = uint8((uint32(d[x*4+k])*a + 127) / 255)
			}
		}
	}
}

// renderPath fills and strokes a path.
func (r *renderer) renderPath(cv gfx.Canvas, p *Path) {
	r.nodes++
	if p.Aliased {
		if a, ok := cv.(interface{ SetAntialias(bool) }); ok {
			cv.Save()
			defer cv.Restore()
			a.SetAntialias(false)
		}
	}
	for _, part := range p.Order.Parts() {
		switch part {
		case PartFill:
			r.fillPath(cv, p)
		case PartStroke:
			r.strokePath(cv, p)
		case PartMarkers:
			if p.Markers != nil {
				r.renderGroup(cv, p.Markers)
			}
		}
	}
}

func (r *renderer) fillPath(cv gfx.Canvas, p *Path) {
	if p.Fill == nil || p.Fill.Opacity <= 0 {
		return
	}
	data := p.Data
	if data.Rule != p.Fill.Rule {
		data = data.Clone()
		data.Rule = p.Fill.Rule
	}
	r.draw(cv, p.Fill.Paint, p.Fill.Opacity, func(paint gfx.Paint) { cv.Fill(data, paint) })
}

func (r *renderer) strokePath(cv gfx.Canvas, p *Path) {
	if p.Stroke == nil || p.Stroke.Opacity <= 0 {
		return
	}
	r.draw(cv, p.Stroke.Paint, p.Stroke.Opacity, func(paint gfx.Paint) { cv.Stroke(p.Data, p.Stroke.StrokeStyle, paint) })
}

// draw turns a Paint into a gfx paint for the current transform and
// calls fn with it.
func (r *renderer) draw(cv gfx.Canvas, paint Paint, opacity float64, fn func(gfx.Paint)) {
	switch pt := paint.(type) {
	case Color:
		fn(withOpacity(pt.Color, opacity))
	case *LinearGradient:
		inv, ok := pt.Transform.Invert()
		if !ok {
			return
		}
		// A linear gradient stays linear under an affine transform:
		// find its start and end points in user space.
		p1 := pt.Transform.Apply(gfx.Point{X: pt.X1, Y: pt.Y1})
		dx, dy := pt.X2-pt.X1, pt.Y2-pt.Y1
		l2 := dx*dx + dy*dy
		// t(p) = ((inv p - P1) . d) / |d|^2; its gradient in user space:
		gx := (inv.A*dx + inv.B*dy) / l2
		gy := (inv.C*dx + inv.D*dy) / l2
		g2 := gx*gx + gy*gy
		if g2 == 0 {
			return
		}
		end := gfx.Point{X: p1.X + gx/g2, Y: p1.Y + gy/g2}
		fn(gfx.LinearGradient{Start: p1, End: end, Stops: gfxStops(pt.Stops, opacity, pt.LinearRGB), Spread: pt.Spread, Unpremultiplied: true})
	case *RadialGradient:
		t := pt.Transform
		if sc, ok := similarity(t); ok {
			c0 := t.Apply(gfx.Point{X: pt.FX, Y: pt.FY})
			c1 := t.Apply(gfx.Point{X: pt.CX, Y: pt.CY})
			fn(gfx.RadialGradient{C0: c0, R0: pt.FR * sc, C1: c1, R1: pt.R * sc, Stops: gfxStops(pt.Stops, opacity, pt.LinearRGB), Spread: pt.Spread, Unpremultiplied: true})
			return
		}
		// Elliptical: render the gradient into an image in device space
		// and paint with it.
		w, h := cv.Size()
		img := r.alloc(w, h)
		if img == nil {
			return
		}
		dev := cv.Transform()
		img.SetTransform(t.Then(dev))
		inv, ok := t.Then(dev).Invert()
		if !ok {
			return
		}
		full := transformRect(gfx.Rect{W: float64(w), H: float64(h)}, inv)
		img.FillRect(full, gfx.RadialGradient{C0: gfx.Point{X: pt.FX, Y: pt.FY}, R0: pt.FR, C1: gfx.Point{X: pt.CX, Y: pt.CY}, R1: pt.R, Stops: gfxStops(pt.Stops, opacity, pt.LinearRGB), Spread: pt.Spread, Unpremultiplied: true})
		devInv, ok := dev.Invert()
		if !ok {
			return
		}
		fn(gfx.Pattern{Image: img, Transform: devInv})
	case *Pattern:
		tile, tm, ok := r.renderTile(cv, pt)
		if !ok {
			return
		}
		cv.Save()
		cv.SetAlpha(opacity)
		// A tile that lands on whole device pixels needs no filtering.
		d := tm.Then(cv.Transform())
		exact := math.Abs(d.A-1) < 1e-9 && math.Abs(d.D-1) < 1e-9 && math.Abs(d.B) < 1e-9 && math.Abs(d.C) < 1e-9 &&
			math.Abs(d.E-math.Round(d.E)) < 1e-6 && math.Abs(d.F-math.Round(d.F)) < 1e-6
		fn(gfx.Pattern{Image: tile, Transform: tm, RepeatX: true, RepeatY: true, Nearest: exact})
		cv.Restore()
	}
}

// similarity reports whether m is a similarity (uniform scale, rotation,
// translation) and its scale.
func similarity(m gfx.Affine) (float64, bool) {
	const eps = 1e-9
	if math.Abs(m.A-m.D) < eps && math.Abs(m.B+m.C) < eps {
		return math.Hypot(m.A, m.B), true
	}
	return 0, false
}

func gfxStops(st []Stop, opacity float64, linear bool) []gfx.Stop {
	out := make([]gfx.Stop, 0, len(st))
	for i, s := range st {
		if i > 0 && s.Offset == 0 {
			// Several stops at 0: the pad colour before the gradient is
			// the first, and the hard stop happens just after 0.
			s.Offset = 1e-6
		}
		c := withOpacity(s.Color, opacity)
		if linear && i > 0 && st[i-1].Offset < s.Offset {
			// Approximate linear-light interpolation with sRGB stops in
			// between.
			const n = 16
			a, b := withOpacity(st[i-1].Color, opacity), c
			for k := 1; k < n; k++ {
				t := float64(k) / n
				out = append(out, gfx.Stop{
					Offset: st[i-1].Offset + (s.Offset-st[i-1].Offset)*t,
					Color:  mixLinear(a, b, t),
				})
			}
		}
		out = append(out, gfx.Stop{Offset: s.Offset, Color: c})
	}
	return out
}

// mixLinear interpolates two colours in linear light (alpha linearly).
func mixLinear(a, b gfx.Color, t float64) gfx.Color {
	ch := func(x, y uint8) uint8 {
		v := srgbToLinear(float64(x)/255)*(1-t) + srgbToLinear(float64(y)/255)*t
		return uint8(math.Round(linearToSRGB(v) * 255))
	}
	return gfx.Color{R: ch(a.R, b.R), G: ch(a.G, b.G), B: ch(a.B, b.B), A: uint8(math.Round(float64(a.A)*(1-t) + float64(b.A)*t))}
}

// linearToSRGB converts linear light in [0, 1] to an sRGB channel.
func linearToSRGB(v float64) float64 {
	if v <= 0.0031308 {
		return 12.92 * v
	}
	return 1.055*math.Pow(v, 1/2.4) - 0.055
}

// renderTile renders a pattern tile at device resolution and returns
// it with the transform from tile pixels to user space.
func (r *renderer) renderTile(cv gfx.Canvas, pt *Pattern) (*gfx.Surface, gfx.Affine, bool) {
	total := pt.Transform.Then(cv.Transform())
	sx := math.Hypot(total.A, total.B)
	sy := math.Hypot(total.C, total.D)
	// Judge the size in float64 before converting: an int product of
	// huge sides wraps (#380), and so does converting a huge float.
	fw := math.Ceil(pt.Rect.W * sx)
	fh := math.Ceil(pt.Rect.H * sy)
	if !(fw > 0 && fh > 0 && fw*fh <= 1<<26) {
		return nil, gfx.Affine{}, false
	}
	tw, th := int(fw), int(fh)
	key := effectKey{pt, total, tw, th}
	if e, ok := r.tiles[key]; ok {
		return e.s, e.tm, e.s != nil
	}
	kx, ky := float64(tw)/pt.Rect.W, float64(th)/pt.Rect.H
	tile := r.alloc(tw, th)
	tm := gfx.Scale(1/kx, 1/ky).Then(gfx.Translate(pt.Rect.X, pt.Rect.Y)).Then(pt.Transform)
	if tile != nil {
		tile.SetTransform(gfx.Translate(-pt.Rect.X, -pt.Rect.Y).Then(gfx.Scale(kx, ky)))
		// Clip paths in force on the canvas are not in force on the tile.
		clipping := r.clipping
		r.clipping = map[effectKey]bool{}
		r.renderGroup(tile, pt.Root)
		r.clipping = clipping
	}
	r.tiles[key] = tileEntry{tile, tm}
	return tile, tm, tile != nil
}

// renderImage draws an image node.
func (r *renderer) renderImage(cv gfx.Canvas, im *Image) {
	r.nodes++
	cv.Save()
	defer cv.Restore()
	if !im.Clip.Empty() {
		cv.ClipRect(im.Clip)
	}
	switch {
	case im.SVG != nil:
		cv.Translate(im.View.X, im.View.Y)
		if im.SVG.Width > 0 && im.SVG.Height > 0 {
			cv.Scale(im.View.W/im.SVG.Width, im.View.H/im.SVG.Height)
		}
		r.renderGroup(cv, im.SVG.Root)
	case im.Raster != nil:
		var key any = im
		if im.src != nil {
			key = im.src
		}
		src, ok := r.images[key]
		if !ok {
			src = gfx.FromImage(im.Raster)
			r.images[key] = src
		}
		if !im.Pixelated {
			cv.DrawImage(src, im.View)
			break
		}
		m := gfx.Scale(im.View.W/float64(src.W), im.View.H/float64(src.H)).Then(gfx.Translate(im.View.X, im.View.Y))
		cv.Fill(gfx.NewPath().Rect(im.View), gfx.Pattern{Image: src, Transform: m, Nearest: true})
	}
}

// renderFiltered renders a group that has filters. Its content is drawn
// offscreen in filter space, which is the device space when the
// transform only scales and translates, and otherwise the group's space
// scaled by the transform's axis lengths, so filters always run
// axis-aligned at device resolution (as Chrome does). Each filter runs
// in turn, then the clip path and mask, and the result is drawn with
// the rest of the transform. A filter that fails (over a limit) leaves
// the group out.
func (r *renderer) renderFiltered(cv gfx.Canvas, g *Group) {
	w, h := cv.Size()
	if w <= 0 || h <= 0 {
		return
	}
	m := cv.Transform()
	fs, post := m, gfx.Identity
	if m.B != 0 || m.C != 0 {
		sx, sy := math.Hypot(m.A, m.B), math.Hypot(m.C, m.D)
		if !(sx > 0 && sy > 0) || math.IsInf(sx, 0) || math.IsInf(sy, 0) {
			return
		}
		fs = gfx.Scale(sx, sy)
		post = gfx.Scale(1/sx, 1/sy).Then(m)
	}
	// Work only within reach of the canvas, on the union of the filter
	// regions: content further than filterMargin pixels outside the
	// canvas is not moved into view.
	area, vis, ok := filterArea(g.Filters, fs, post, w, h)
	if !ok {
		return
	}
	if px := float64(area.Dx()) * float64(area.Dy()); px > maxFilterPixels {
		// Too many pixels: filter at a lower resolution and scale the
		// result up, as browsers do, rather than leave the group out.
		k := math.Sqrt(maxFilterPixels/px) * 0.99
		fs, post = fs.Then(gfx.Scale(k, k)), gfx.Scale(1/k, 1/k).Then(post)
		if area, vis, ok = filterArea(g.Filters, fs, post, w, h); !ok || float64(area.Dx())*float64(area.Dy()) > maxFilterPixels {
			return
		}
	}
	fsInv, ok := fs.Invert()
	if !ok {
		return
	}
	lm := fs.Then(gfx.Translate(-float64(area.Min.X), -float64(area.Min.Y)))
	layer := r.alloc(area.Dx(), area.Dy())
	if layer == nil {
		return
	}
	defer r.release(layer)
	layer.SetTransform(lm)
	// Clip paths in force on the outer canvas are not in force on the
	// layer.
	clipping := r.clipping
	r.clipping = map[effectKey]bool{}
	for _, ch := range g.Children {
		r.renderNode(layer, ch)
	}
	r.clipping = clipping
	layer.ResetState()
	visUser := transformRect(vis, fsInv)
	for _, f := range g.Filters {
		if r.filterSpent >= r.filterWork || f.Graph == nil {
			return
		}
		gr := *f.Graph
		gr.Region = gr.Region.Intersect(visUser)
		if len(f.images) > 0 {
			// feImage content renders with this renderer, sharing its
			// budgets.
			gr.Nodes = append([]fg.Node(nil), gr.Nodes...)
			for i, content := range f.images {
				gr.Nodes[i].Op = fg.Image{Draw: func(cv gfx.Canvas) { r.drawFeImage(cv, content) }}
			}
		}
		px := int64(area.Dx()) * int64(area.Dy())
		// Work and live buffers are counted across nested feImage
		// renderings too, so their limits bound them all together.
		out, at, err := gr.Apply(layer, &fg.Options{Transform: lm, MaxWork: r.filterWork, Work: &r.filterSpent,
			MaxPixels: maxFilterPixels, MaxLive: max(fg.DefaultMaxLive, 8*px), Live: &r.filterLive})
		if err != nil {
			return
		}
		clear(layer.Pix)
		if out != nil {
			pasteAt(layer, out, at)
		}
	}
	if g.ClipPath != nil {
		r.applyClip(layer, g.ClipPath, lm)
	}
	if g.Mask != nil {
		r.applyMask(layer, g.Mask, lm)
	}
	cv.SetTransform(post)
	cv.SaveLayer(g.Opacity, g.BlendMode)
	cv.DrawImage(layer, gfx.Rect{X: float64(area.Min.X), Y: float64(area.Min.Y), W: float64(area.Dx()), H: float64(area.Dy())})
	cv.Restore()
}

// filterArea returns the pixels of filter space to work on: the union
// of the filters' regions under fs, within filterMargin pixels of the
// w by h canvas that post maps filter space onto, and that bound.
func filterArea(fl []*Filter, fs, post gfx.Affine, w, h int) (image.Rectangle, gfx.Rect, bool) {
	postInv, ok := post.Invert()
	if !ok {
		return image.Rectangle{}, gfx.Rect{}, false
	}
	const m = filterMargin
	vis := transformRect(gfx.Rect{X: -m, Y: -m, W: float64(w) + 2*m, H: float64(h) + 2*m}, postInv)
	var reg gfx.Rect
	for i, f := range fl {
		fr := transformRect(f.Rect, fs).Intersect(vis)
		if i == 0 {
			reg = fr
			continue
		}
		if fr.Empty() {
			continue
		}
		if reg.Empty() {
			reg = fr
			continue
		}
		x0, y0 := math.Min(reg.X, fr.X), math.Min(reg.Y, fr.Y)
		x1, y1 := math.Max(reg.X+reg.W, fr.X+fr.W), math.Max(reg.Y+reg.H, fr.Y+fr.H)
		reg = gfx.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
	}
	if reg.Empty() || !(math.Abs(reg.X)+reg.W < 1<<29 && math.Abs(reg.Y)+reg.H < 1<<29) {
		return image.Rectangle{}, vis, false
	}
	area := image.Rect(int(math.Floor(reg.X)), int(math.Floor(reg.Y)), int(math.Ceil(reg.X+reg.W)), int(math.Ceil(reg.Y+reg.H)))
	return area, vis, !area.Empty()
}

// drawFeImage renders feImage content for a filter, at most
// maxFeImageDepth feImages deep.
func (r *renderer) drawFeImage(cv gfx.Canvas, n Node) {
	if r.feDepth >= maxFeImageDepth {
		return
	}
	// Clip paths in force on the outer canvas are not in force on this
	// one.
	clipping := r.clipping
	r.clipping = map[effectKey]bool{}
	r.feDepth++
	defer func() { r.feDepth--; r.clipping = clipping }()
	r.renderNode(cv, n)
}

// pasteAt copies src into dst with src's top-left pixel at at,
// clipped to dst.
func pasteAt(dst, src *gfx.Surface, at image.Point) {
	r := image.Rect(at.X, at.Y, at.X+src.W, at.Y+src.H).Intersect(image.Rect(0, 0, dst.W, dst.H))
	for y := r.Min.Y; y < r.Max.Y; y++ {
		copy(dst.Pix[y*dst.Stride+r.Min.X*4:y*dst.Stride+r.Max.X*4], src.Pix[(y-at.Y)*src.Stride+(r.Min.X-at.X)*4:])
	}
}

// srgbToLinear converts an sRGB channel in [0, 1] to linear light.
func srgbToLinear(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}
