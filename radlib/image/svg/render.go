package svg

import (
	"image"
	"math"
	"slices"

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
// transform and clip, with the document's Width by Height px at the origin.
// The canvas's opacity and blend mode aren't used: to fade the whole drawing
// or to blend it, call Render between SaveLayer and Restore.
//
// Clip paths, masks, patterns and filters need offscreen pixels; they are
// rendered into surfaces, larger than the canvas where a filter brings in
// what is around it (see Limits in the package documentation), and drawn as
// images.
// The surfaces are used again, so a canvas that records what is drawn must
// copy them. A shape without anti-aliasing (Path.Aliased) is drawn so on a
// canvas that has the method SetAntialias(bool), as *gfx.Surface does.
func (d *Document) Render(cv gfx.Canvas) {
	d.render(cv)
}

// render is Render, returning the renderer so that tests can read its
// work count.
func (d *Document) render(cv gfx.Canvas) *renderer {
	w, h := cv.Size()
	r := newRenderer(w, h)
	r.start(cv, d.Root)
	return r
}

// RenderNode draws one node of a tree, in the canvas's current
// transform (which stands for the node's parent coordinates), as
// [Document.Render] does.
//
// Experimental: the render tree may still change.
func RenderNode(cv gfx.Canvas, n Node) {
	w, h := cv.Size()
	newRenderer(w, h).start(cv, n)
}

// start draws n with the opacity and blend mode that a new canvas has.
func (r *renderer) start(cv gfx.Canvas, n Node) {
	cv.Save()
	defer cv.Restore()
	cv.SetAlpha(1)
	cv.SetBlendMode(gfx.SrcOver)
	r.renderNode(cv, n)
}

// renderBudget is how many offscreen pixels one rendering may use, as a
// multiple of the canvas's pixels (at least maxOffscreen): masks,
// clip paths, patterns and filters each render offscreen, and nested
// references multiply. Past it, offscreen content is left out.
const (
	renderBudget = 32
	maxOffscreen = 1 << 24
	// minLive is the least limit of live layer pixels: two of the
	// largest filter layers.
	minLive = 2 * maxFilterPixels
)

// workPerPixel is how much work the filters, the offscreen content and
// the colour glyphs of one rendering may take in total, for each pixel
// of the canvas grown by workMargin pixels on every side. A unit is
// filtergraph's, about a nanosecond: the budget is about a microsecond
// per output pixel. The margin gives small canvases, whose filters
// mostly work around the canvas, enough for ordinary documents. The
// budget grows with the canvas like the work does, so what a document
// may do does not depend on the size it is drawn at.
const (
	workPerPixel = 1024
	workMargin   = 256
)

// The work of offscreen content, in units per pixel unless noted.
const (
	workOffscreen = 8   // making, applying and drawing an offscreen surface
	workSolid     = 2   // filling with an opaque colour
	workBlend     = 6   // with a translucent one
	workGradient  = 16  // with a gradient
	workImage     = 25  // with an image or a pattern
	workLayer     = 14  // an opacity or blend layer
	workNode      = 500 // each path, group and image, whatever its size
	workSegment   = 100 // each segment of a path filled or clipped to
	workDash      = 400 // each segment or dash of a path stroked
	workPoint     = 40  // each point of the circles of round joins and caps
)

// Filter limits: a filtered group works on at most maxFilterPixels
// pixels, and on at most filterPasses times the pixels the work budget
// is counted by; past that it is filtered at a lower resolution. It
// reaches as far past the canvas as its filters bring content in from,
// up to maxFilterReach times the canvas's larger side. feImage content
// nests at most maxFeImageDepth deep.
const (
	maxFilterPixels = 1 << 24
	filterPasses    = 8
	maxFilterReach  = 8
	maxFeImageDepth = 4
)

// A renderer holds the state of one rendering: the offscreen budget and
// the masks, clip paths, pattern tiles and images already rendered, so
// that a shared reference is rendered once.
type renderer struct {
	budget int64
	// live counts the pixels of the opacity, blend and filter layers and
	// clip masks open now; liveMax bounds it, and livePeak is the most
	// there were.
	live, liveMax, livePeak int64
	masks                   map[effectKey]*gfx.Surface
	clips                   map[effectKey]*gfx.Surface
	tiles                   map[effectKey]tileEntry
	images                  map[any]*gfx.Surface // by *loaded, else by *Image
	// free holds released pixel buffers by size, pooled pixels of them.
	free   map[[2]int][][]byte
	pooled int64
	// used holds the clip paths and masks used once, by device transform,
	// and boxes where groups draw.
	used  map[effectKey]bool
	boxes conv
	// clipping holds the simple clip paths in force, by device
	// transform.
	clipping map[effectKey]bool
	// work counts the work of all filters, offscreen content and colour
	// glyphs in one rendering; maxWork bounds it.
	work, maxWork int64
	// dropped counts what was left out because of this or another limit
	// of the rendering: a mask, clip path, tile or filter input that
	// lacks something is not used.
	dropped int
	// crowded counts those of them that found too many layers open. They
	// may fit later, so what lacks them is not remembered as missing.
	crowded int
	// offscreen is above 0 while drawing on an offscreen surface rather
	// than on the canvas.
	offscreen int
	// filterPixels is the most pixels a filtered group works on.
	filterPixels float64
	// filterLive counts the pixels of filter buffers alive now, across
	// nested feImage renderings.
	filterLive int64
	// feDepth counts the feImage renderings in progress.
	feDepth int
	// sizes remembers the sizes of paths, whose work is charged each
	// time they are drawn offscreen.
	sizes map[*gfx.Path]pathSize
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
	if live < minLive {
		live = minLive
	}
	area := (float64(w) + 2*workMargin) * (float64(h) + 2*workMargin)
	return &renderer{budget: b, liveMax: live, maxWork: int64(area * workPerPixel), filterPixels: math.Min(maxFilterPixels, area*filterPasses), masks: map[effectKey]*gfx.Surface{}, clips: map[effectKey]*gfx.Surface{}, tiles: map[effectKey]tileEntry{}, images: map[any]*gfx.Surface{}, free: map[[2]int][][]byte{}, clipping: map[effectKey]bool{}, used: map[effectKey]bool{}}
}

// spend charges work to the rendering's budget, or reports false, with
// nothing charged, when it does not fit.
func (r *renderer) spend(units float64) bool {
	if !(units <= float64(r.maxWork-r.work)) {
		r.dropped++
		return false
	}
	r.work += int64(units)
	return true
}

// spendDraw charges for painting a part of an offscreen surface: rc, in
// user units, at perPixel units a pixel. What is painted straight on the
// canvas is not charged: no reference multiplies it.
func (r *renderer) spendDraw(cv gfx.Canvas, rc gfx.Rect, perPixel float64) bool {
	if r.offscreen == 0 {
		return true
	}
	w, h := cv.Size()
	d := transformRect(rc, cv.Transform()).Intersect(gfx.Rect{W: float64(w), H: float64(h)})
	return r.spend(math.Max(0, d.W) * math.Max(0, d.H) * perPixel)
}

// segments counts a path's segments.
func segments(p *gfx.Path) int {
	n := 0
	p.Walk(func(gfx.PathOp, []gfx.Point) { n++ })
	return n
}

// pathSize is the number of segments of a path, how many of them are
// curves, and the length of its control polygon.
type pathSize struct{ segs, curves, length float64 }

// lines estimates how many lines gfx draws the path with at a scale: a
// curve takes about the square root of its length, up to 1000.
func (s pathSize) lines(scale float64) float64 {
	if s.curves == 0 {
		return s.segs
	}
	return s.segs + s.curves*math.Min(1000, 2*math.Sqrt(s.length*scale/s.curves))
}

// dashes estimates how many dashes a stroke of the path has. gfx draws
// a stroke of more than maxDashes solid. The control polygon of a curve
// is longer than the curve, so one a few times past the limit may still
// be dashed.
func (s pathSize) dashes(st *Stroke) float64 {
	const maxDashes = 1 << 18
	total := 0.0
	for _, d := range st.Dash {
		total += d
	}
	if !(total > 0) {
		return 0
	}
	n := s.length / total * float64(len(st.Dash))
	if n > 4*maxDashes || (s.curves == 0 && n > maxDashes) || math.IsNaN(n) {
		return 0
	}
	return math.Min(n, maxDashes)
}

// measure sizes a path.
func measure(p *gfx.Path) pathSize {
	var s pathSize
	var cur, start gfx.Point
	to := func(q gfx.Point) {
		s.length += math.Hypot(q.X-cur.X, q.Y-cur.Y)
		cur = q
	}
	p.Walk(func(op gfx.PathOp, pts []gfx.Point) {
		s.segs++
		switch op {
		case gfx.PathMoveTo:
			cur, start = pts[0], pts[0]
		case gfx.PathClose:
			to(start)
		default:
			if len(pts) > 1 {
				s.curves++
			}
			for _, q := range pts {
				to(q)
			}
		}
	})
	return s
}

// size measures a path, once per rendering.
func (r *renderer) size(p *gfx.Path) pathSize {
	s, ok := r.sizes[p]
	if !ok {
		s = measure(p)
		if r.sizes == nil {
			r.sizes = map[*gfx.Path]pathSize{}
		}
		r.sizes[p] = s
	}
	return s
}

// strokeWork is the work of a stroke's outline at a scale: its lines and
// dashes, and the circles that round joins and caps draw at their ends.
func (r *renderer) strokeWork(p *gfx.Path, st *Stroke, scale float64) float64 {
	const maxCircle, maxPoints = 512, 1 << 23 // gfx's limits
	s := r.size(p)
	n := s.lines(scale) + s.dashes(st)
	w := n * workDash
	if st.Join == gfx.RoundJoin || st.Cap == gfx.RoundCap {
		pts := math.Min(maxCircle, 8+8*math.Sqrt(st.Width*scale))
		w += math.Min(maxPoints, 2*n*pts) * workPoint
	}
	return w
}

// scaleOf is how much a transform lengthens lines at most, about.
func scaleOf(m gfx.Affine) float64 {
	return math.Max(math.Hypot(m.A, m.B), math.Hypot(m.C, m.D))
}

// inside runs fn, which draws on an offscreen surface. Clip paths in
// force on the outer canvas are not in force there.
func (r *renderer) inside(fn func()) {
	clipping := r.clipping
	r.clipping = map[effectKey]bool{}
	r.offscreen++
	fn()
	r.offscreen--
	r.clipping = clipping
}

// open counts n pixels of a layer as live until the returned function is
// called, or reports false past the limit.
func (r *renderer) open(n int64) (func(), bool) {
	if r.live+n > r.liveMax {
		r.dropped++
		r.crowded++
		return nil, false
	}
	r.live += n
	r.livePeak = max(r.livePeak, r.live)
	return func() { r.live -= n }, true
}

// alloc returns a new offscreen surface, or nil past the budget.
func (r *renderer) alloc(w, h int) *gfx.Surface {
	n := int64(w) * int64(h)
	if n > r.budget {
		r.budget = 0
		r.dropped++
		return nil
	}
	if !r.spend(float64(n) * workOffscreen) {
		return nil
	}
	r.budget -= n
	return r.surface(w, h)
}

// surface returns a new or reused surface.
func (r *renderer) surface(w, h int) *gfx.Surface {
	if pool := r.free[[2]int{w, h}]; len(pool) > 0 {
		r.pooled -= int64(w) * int64(h)
		pix := pool[len(pool)-1]
		r.free[[2]int{w, h}] = pool[:len(pool)-1]
		clear(pix)
		return gfx.NewSurfaceFrom(pix, w, h, w*4)
	}
	return gfx.NewSurface(w, h)
}

// release returns a surface that is no longer needed, for reuse.
func (r *renderer) release(s *gfx.Surface) {
	if s == nil || s.Stride != s.W*4 {
		return
	}
	// Surfaces of many sizes are not worth keeping.
	if n := int64(s.W) * int64(s.H); r.pooled+n <= r.liveMax/4 {
		r.pooled += n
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
	case *Glyph:
		r.renderGlyph(cv, n)
	}
}

func (r *renderer) renderGroup(cv gfx.Canvas, g *Group) {
	if g == nil {
		return
	}
	r.nodes++
	g = collapse(g)
	if r.offscreen > 0 && !r.spend(workNode) {
		return
	}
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
			if !r.clipping[key] {
				p := cp.Root.Children[0].(*Path)
				if r.offscreen > 0 && !r.spend(float64(n)*workOffscreen+r.size(p.Data).lines(scaleOf(m))*workSegment) {
					return
				}
				done, ok := r.open(n)
				if !ok {
					return
				}
				r.clipping[key] = true
				defer func() { delete(r.clipping, key); done() }()
				cv.Concat(cp.Transform)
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
		if r.offscreen > 0 && !r.spend(float64(n)*workLayer) {
			return
		}
		done, ok := r.open(n)
		if !ok {
			return
		}
		cv.SaveLayer(g.Opacity, g.BlendMode)
		for _, ch := range g.Children {
			r.renderNode(cv, ch)
		}
		cv.Restore()
		done()
		return
	}
	if len(g.Filters) > 0 {
		r.renderFiltered(cv, g)
		return
	}
	// Render offscreen, then clip and mask the pixels. The layer covers
	// only the device area the clip path and mask let through, and of that
	// what the content draws on.
	w, h := cv.Size()
	if w <= 0 || h <= 0 {
		return
	}
	m := cv.Transform()
	area := image.Rect(0, 0, w, h)
	limit := func(rc gfx.Rect, t gfx.Affine) {
		d := transformRect(rc, t.Then(m))
		area = area.Intersect(pixelsOf(d))
	}
	if g.Mask != nil {
		limit(g.Mask.Rect, gfx.Identity)
	}
	if g.ClipPath != nil {
		limit(groupBounds(g.ClipPath.Root), g.ClipPath.Transform)
	}
	full := area
	box, ok := r.boxes.visualBounds(g)
	if !ok {
		return
	}
	limit(box, gfx.Identity)
	area = area.Inset(-1).Intersect(full) // for what rounds outward
	if area.Empty() {
		return
	}
	lm := m.Then(gfx.Translate(-float64(area.Min.X), -float64(area.Min.Y)))
	layer := r.alloc(area.Dx(), area.Dy())
	if layer == nil {
		return
	}
	layer.SetTransform(lm)
	r.inside(func() {
		for _, ch := range g.Children {
			r.renderNode(layer, ch)
		}
	})
	win := window{m, area, full}
	if g.ClipPath != nil {
		r.applyClip(layer, g.ClipPath, win)
	}
	if g.Mask != nil {
		r.applyMask(layer, g.Mask, win)
	}
	cv.SetTransform(gfx.Identity)
	r.drawLayer(cv, g, layer, area)
	r.release(layer)
}

// drawLayer draws a group's finished layer, whose pixels cover area in
// the canvas's current transform, with the group's opacity and blend
// mode. It touches only the part of the canvas under it.
func (r *renderer) drawLayer(cv gfx.Canvas, g *Group, layer *gfx.Surface, area image.Rectangle) {
	rc := gfx.Rect{X: float64(area.Min.X), Y: float64(area.Min.Y), W: float64(area.Dx()), H: float64(area.Dy())}
	cv.Save()
	defer cv.Restore()
	if g.BlendMode == gfx.SrcOver {
		cv.SetAlpha(g.Opacity)
		cv.DrawImage(layer, rc)
		return
	}
	m := cv.Transform()
	w, h := cv.Size()
	d := transformRect(rc, m).Intersect(gfx.Rect{W: float64(w), H: float64(h)})
	if d.Empty() {
		return
	}
	box := pixelsOf(d)
	done, ok := r.open(int64(box.Dx()) * int64(box.Dy()))
	if !ok {
		return
	}
	defer done()
	cv.SetTransform(gfx.Identity)
	cv.ClipRect(gfx.Rect{X: float64(box.Min.X), Y: float64(box.Min.Y), W: float64(box.Dx()), H: float64(box.Dy())})
	cv.SetTransform(m)
	cv.SaveLayer(g.Opacity, g.BlendMode)
	cv.DrawImage(layer, rc)
	cv.Restore()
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
	if cp.ClipPath != nil || cp.Root == nil || len(cp.Root.Children) != 1 || cp.Root.Transform != gfx.Identity {
		return false
	}
	p, ok := cp.Root.Children[0].(*Path)
	return ok && p.Data != nil && p.Fill != nil && !p.Aliased
}

// coverage renders a group into an alpha mask of the canvas size.
func (r *renderer) coverage(g *Group, m gfx.Affine, w, h int) *gfx.Surface {
	s := r.alloc(w, h)
	if s == nil {
		return nil
	}
	s.SetTransform(m)
	dropped := r.dropped
	r.inside(func() { r.renderGroup(s, g) })
	if r.dropped != dropped {
		return nil // incomplete
	}
	return s
}

// A window is the part of a drawing that a layer shows.
type window struct {
	m    gfx.Affine      // of the drawing
	area image.Rectangle // the layer's place in it
	full image.Rectangle // what the clip path and mask let through, around area
}

// over is the window of a surface that is drawn on under m.
func over(s *gfx.Surface, m gfx.Affine) window { return window{m, s.Bounds(), s.Bounds()} }

// applyClip multiplies a layer by a clip path's coverage.
func (r *renderer) applyClip(layer *gfx.Surface, cp *ClipPath, win window) {
	key, at := r.share(cp, win)
	w, h, m := key.w, key.h, key.m
	cov, ok := r.clips[key]
	if !ok {
		crowded := r.crowded
		cov = r.coverage(cp.Root, cp.Transform.Then(m), w, h)
		if cov != nil && cp.ClipPath != nil {
			r.applyClip(cov, cp.ClipPath, over(cov, m))
		}
		if cov != nil || r.crowded == crowded {
			r.clips[key] = cov
		}
	}
	if cov == nil {
		r.dropped++
		clear(layer.Pix) // over budget: clip everything
		return
	}
	multiplyAlpha(layer, cov, at)
}

// share says how much of a clip path or mask to draw for a layer, and where
// the layer lies in it. What is used for the second time is drawn in full
// and kept, so that every layer after that has it for nothing, unless that
// takes much of what is left of the budget.
func (r *renderer) share(node any, win window) (effectKey, image.Point) {
	key := func(a image.Rectangle) effectKey {
		return effectKey{node, win.m.Then(gfx.Translate(-float64(a.Min.X), -float64(a.Min.Y))), a.Dx(), a.Dy()}
	}
	k := key(win.full)
	large := int64(k.w)*int64(k.h) > r.budget/8 && r.masks[k] == nil && r.clips[k] == nil
	if win.area != win.full && (large || !r.used[k]) {
		r.used[k] = true
		return key(win.area), image.Point{}
	}
	return k, win.area.Min.Sub(win.full.Min)
}

// applyMask multiplies a layer by a mask's luminance or alpha.
func (r *renderer) applyMask(layer *gfx.Surface, mk *Mask, win window) {
	key, at := r.share(mk, win)
	w, h, m := key.w, key.h, key.m
	s, ok := r.masks[key]
	if !ok {
		crowded := r.crowded
		s = r.maskSurface(mk, m, w, h)
		if s != nil || r.crowded == crowded {
			r.masks[key] = s
		}
	}
	if s == nil {
		r.dropped++
		clear(layer.Pix) // over budget: mask everything
		return
	}
	multiplyAlpha(layer, s, at)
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
	dropped := r.dropped
	r.inside(func() { r.renderGroup(s, mk.Root) })
	if r.dropped != dropped {
		return nil // incomplete
	}
	if mk.Mask != nil {
		r.applyMask(s, mk.Mask, over(s, m))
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

// multiplyAlpha scales every pixel of dst by the alpha of mask, in which
// dst begins at a point.
func multiplyAlpha(dst, mask *gfx.Surface, at image.Point) {
	for y := 0; y < dst.H; y++ {
		d := dst.Pix[y*dst.Stride : y*dst.Stride+dst.W*4]
		from := (y+at.Y)*mask.Stride + at.X*4
		mrow := mask.Pix[from : from+dst.W*4]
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
	if p.Data == nil {
		return
	}
	r.nodes++
	if r.offscreen > 0 && !r.spend(workNode) {
		return
	}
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
	if r.offscreen > 0 && !r.spend(r.size(p.Data).lines(scaleOf(cv.Transform()))*workSegment) {
		return
	}
	if !r.spendDraw(cv, p.Data.Bounds(), paintWork(p.Fill.Paint, p.Fill.Opacity)) {
		return
	}
	data := p.Data
	if data.Rule != p.Fill.Rule {
		data = data.Clone()
		data.Rule = p.Fill.Rule
	}
	if g, ok := p.Fill.Paint.(*RadialGradient); ok {
		if _, round := similarity(g.Transform); !round {
			// An elliptical gradient is a round one in its own space: fill
			// the path from there.
			inv, ok := g.Transform.Invert()
			if !ok {
				return
			}
			cv.Save()
			cv.Concat(g.Transform)
			cv.Fill(data.Clone().Transform(inv), roundGradient(g, p.Fill.Opacity))
			cv.Restore()
			return
		}
	}
	r.draw(cv, p.Fill.Paint, p.Fill.Opacity, p.Data.Bounds(), func(paint gfx.Paint) { cv.Fill(data, paint) })
}

func (r *renderer) strokePath(cv gfx.Canvas, p *Path) {
	if p.Stroke == nil || p.Stroke.Opacity <= 0 {
		return
	}
	if r.offscreen > 0 && !r.spend(r.strokeWork(p.Data, p.Stroke, scaleOf(cv.Transform()))) {
		return
	}
	box := growRect(p.Data.Bounds(), strokeReach(p.Stroke))
	if !r.spendDraw(cv, box, paintWork(p.Stroke.Paint, p.Stroke.Opacity)) {
		return
	}
	r.draw(cv, p.Stroke.Paint, p.Stroke.Opacity, box, func(paint gfx.Paint) { cv.Stroke(p.Data, p.Stroke.StrokeStyle, paint) })
}

// paintWork is the work a paint takes per pixel.
func paintWork(p Paint, opacity float64) float64 {
	switch p := p.(type) {
	case Color:
		if opacity < 1 || p.A < 255 {
			return workBlend
		}
		return workSolid
	case *Pattern:
		return workImage
	}
	return workGradient
}

// draw turns a Paint into a gfx paint for the current transform and
// calls fn with it, which paints inside box.
func (r *renderer) draw(cv gfx.Canvas, paint Paint, opacity float64, box gfx.Rect, fn func(gfx.Paint)) {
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
		// Elliptical: render the gradient into an image of the box in
		// device space and paint with it.
		w, h := cv.Size()
		dev := cv.Transform()
		devInv, ok := dev.Invert()
		if !ok {
			return
		}
		area := pixelsOf(transformRect(box, dev)).Inset(-2).Intersect(image.Rect(-2, -2, w+2, h+2))
		if area.Empty() {
			return
		}
		m := t.Then(dev).Then(gfx.Translate(-float64(area.Min.X), -float64(area.Min.Y)))
		inv, ok := m.Invert()
		if !ok {
			return
		}
		img := r.alloc(area.Dx(), area.Dy())
		if img == nil {
			return
		}
		img.SetTransform(m)
		img.FillRect(transformRect(gfx.RectFrom(img.Bounds()), inv), roundGradient(pt, opacity))
		fn(gfx.Pattern{Image: img, Transform: gfx.Translate(float64(area.Min.X), float64(area.Min.Y)).Then(devInv)})
		r.release(img)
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

// roundGradient is a radial gradient in its own space, before its
// transform.
func roundGradient(g *RadialGradient, opacity float64) gfx.RadialGradient {
	return gfx.RadialGradient{C0: gfx.Point{X: g.FX, Y: g.FY}, R0: g.FR, C1: gfx.Point{X: g.CX, Y: g.CY}, R1: g.R, Stops: gfxStops(g.Stops, opacity, g.LinearRGB), Spread: g.Spread, Unpremultiplied: true}
}

// pixelsOf is the smallest box of whole pixels around a rectangle, as far
// out as any canvas reaches.
func pixelsOf(r gfx.Rect) image.Rectangle {
	px := func(v float64) int { return int(min(max(v, -1<<30), 1<<30)) }
	return image.Rect(px(math.Floor(r.X)), px(math.Floor(r.Y)), px(math.Ceil(r.X+r.W)), px(math.Ceil(r.Y+r.H)))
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
		if fw > 0 && fh > 0 {
			r.dropped++
		}
		return nil, gfx.Affine{}, false
	}
	tw, th := int(fw), int(fh)
	key := effectKey{pt, total, tw, th}
	if e, ok := r.tiles[key]; ok {
		if e.s == nil {
			r.dropped++
		}
		return e.s, e.tm, e.s != nil
	}
	kx, ky := float64(tw)/pt.Rect.W, float64(th)/pt.Rect.H
	crowded := r.crowded
	tile := r.alloc(tw, th)
	tm := gfx.Scale(1/kx, 1/ky).Then(gfx.Translate(pt.Rect.X, pt.Rect.Y)).Then(pt.Transform)
	if tile != nil {
		tile.SetTransform(gfx.Translate(-pt.Rect.X, -pt.Rect.Y).Then(gfx.Scale(kx, ky)))
		dropped := r.dropped
		r.inside(func() { r.renderGroup(tile, pt.Root) })
		if r.dropped != dropped {
			tile = nil // incomplete
		}
	}
	if tile != nil || r.crowded == crowded {
		r.tiles[key] = tileEntry{tile, tm}
	}
	return tile, tm, tile != nil
}

// renderImage draws an image node.
func (r *renderer) renderImage(cv gfx.Canvas, im *Image) {
	r.nodes++
	if im.Raster != nil && !r.spendDraw(cv, im.View, workImage) {
		return
	}
	cv.Save()
	defer cv.Restore()
	if !im.Clip.Empty() {
		cv.ClipRect(im.Clip)
	}
	if im.SVG != nil {
		cv.ClipRect(im.View) // nothing outside the picture shows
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
		if im.src != nil && im.Raster == im.src.raster {
			key = im.src // several images can show it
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
	// regions: content further outside it is not moved into view.
	area, vis, ok := filterArea(g.Filters, fs, post, w, h)
	if !ok {
		return
	}
	// Too many pixels are filtered at a lower resolution and the result
	// scaled up, as browsers do, rather than leaving the group out.
	for try := 0; float64(area.Dx())*float64(area.Dy()) > r.filterPixels; try++ {
		if try == 4 {
			r.dropped++
			return
		}
		k := math.Sqrt(r.filterPixels/(float64(area.Dx())*float64(area.Dy()))) * 0.98
		fs, post = fs.Then(gfx.Scale(k, k)), gfx.Scale(1/k, 1/k).Then(post)
		if area, vis, ok = filterArea(g.Filters, fs, post, w, h); !ok {
			return
		}
	}
	fsInv, ok := fs.Invert()
	if !ok {
		return
	}
	lm := fs.Then(gfx.Translate(-float64(area.Min.X), -float64(area.Min.Y)))
	px := int64(area.Dx()) * int64(area.Dy())
	// The layer, and drawing it onto the canvas, scaled or rotated.
	seen := transformRect(gfx.Rect{X: float64(area.Min.X), Y: float64(area.Min.Y), W: float64(area.Dx()), H: float64(area.Dy())}, post).
		Intersect(gfx.Rect{W: float64(w), H: float64(h)})
	if seen.Empty() {
		return
	}
	cost := float64(px)*workOffscreen + workNode
	if post != gfx.Identity || g.Opacity < 1 || g.BlendMode != gfx.SrcOver {
		cost += seen.W * seen.H * (workImage + workLayer)
	}
	if !r.spend(cost) {
		return
	}
	done, ok := r.open(px)
	if !ok {
		return
	}
	defer done()
	layer := r.surface(area.Dx(), area.Dy())
	defer r.release(layer)
	layer.SetTransform(lm)
	dropped := r.dropped
	r.inside(func() {
		for _, ch := range g.Children {
			r.renderNode(layer, ch)
		}
	})
	if r.dropped != dropped {
		return // incomplete
	}
	layer.ResetState()
	visUser := transformRect(vis, fsInv)
	for _, f := range g.Filters {
		if f.Graph == nil {
			return
		}
		gr := *f.Graph
		gr.Region = gr.Region.Intersect(visUser)
		copied := false
		for i, n := range gr.Nodes {
			im, _ := n.Op.(fg.Image)
			content, ok := im.Content.(imageNode)
			if !ok {
				continue
			}
			if !copied {
				copied, gr.Nodes = true, slices.Clone(gr.Nodes)
			}
			// feImage content renders with this renderer, sharing its
			// budgets.
			gr.Nodes[i].Op = fg.Image{Draw: func(cv gfx.Canvas) { r.drawFeImage(cv, content.Node) }}
		}
		// Work and live buffers are counted across nested feImage
		// renderings too, so their limits bound them all together.
		out, at, err := gr.Apply(layer, &fg.Options{Transform: lm, MaxWork: r.maxWork, Work: &r.work,
			MaxPixels: maxFilterPixels, MaxLive: max(min(r.liveMax, fg.DefaultMaxLive), 8*px), Live: &r.filterLive})
		if err != nil {
			r.dropped++
			return
		}
		if r.dropped != dropped {
			return // an feImage is incomplete
		}
		clear(layer.Pix)
		if out != nil {
			pasteAt(layer, out, at)
		}
	}
	if g.ClipPath != nil {
		r.applyClip(layer, g.ClipPath, over(layer, lm))
	}
	if g.Mask != nil {
		r.applyMask(layer, g.Mask, over(layer, lm))
	}
	cv.SetTransform(post)
	r.drawLayer(cv, g, layer, area)
}

// filterArea returns the pixels of filter space to work on: the union
// of the filters' regions under fs, within the filters' reach of the w
// by h canvas that post maps filter space onto, and that bound.
func filterArea(fl []*Filter, fs, post gfx.Affine, w, h int) (image.Rectangle, gfx.Rect, bool) {
	postInv, ok := post.Invert()
	if !ok {
		return image.Rectangle{}, gfx.Rect{}, false
	}
	vis := transformRect(gfx.Rect{W: float64(w), H: float64(h)}, postInv)
	side := math.Max(vis.W, vis.H)
	mx, my := 0.0, 0.0
	for _, f := range fl {
		if f.Graph == nil {
			continue
		}
		x, y := f.Graph.Reach(fs)
		mx, my = mx+x, my+y
	}
	reach := func(d float64) float64 {
		if math.IsInf(d, 1) {
			// Tiles repeat what is at most a canvas away.
			return math.Max(side, workMargin) + 2
		}
		return math.Min(d, maxFilterReach*side) + 2 // for smoothing at the edge
	}
	mx, my = reach(mx), reach(my)
	vis = gfx.Rect{X: vis.X - mx, Y: vis.Y - my, W: vis.W + 2*mx, H: vis.H + 2*my}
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
	area := pixelsOf(reg)
	return area, vis, !area.Empty()
}

// drawFeImage renders feImage content for a filter, at most
// maxFeImageDepth feImages deep.
func (r *renderer) drawFeImage(cv gfx.Canvas, n Node) {
	if r.feDepth >= maxFeImageDepth {
		return
	}
	r.feDepth++
	r.inside(func() { r.renderNode(cv, n) })
	r.feDepth--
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
