package ass

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// This file follows the drawing in libass' ass_render.c (ISC licence, see
// NOTICE), which explains the error estimates in full.

// shapeOutline is what is drawn of a glyph, a drawing or a border, before it
// is placed.
type shapeOutline struct {
	o            outline
	inner        *outline // of a border
	box          rect
	advance, asc int32
}

func (s *shapeOutline) size() int {
	n := 8*len(s.o.pts) + len(s.o.segs)
	if s.inner != nil {
		n += 8*len(s.inner.pts) + len(s.inner.segs)
	}
	return n
}

func (s *shapeOutline) measure() {
	s.box = s.o.bounds()
	if s.inner != nil {
		s.box.union(s.inner.bounds())
	}
	if s.box.empty() {
		s.box = rect{}
	}
}

// shapeKey names an outline: a letter, a drawing, or another one's border.
type shapeKey struct {
	file  *fontFile
	id    sfnt.GlyphID
	flags uint8

	drawing string

	of     *shapeOutline
	bx, by int32
	sx, sy int
}

func (r *Renderer) letter(f *fontFile, id sfnt.GlyphID, flags uint8) *shapeOutline {
	k := shapeKey{file: f, id: id, flags: flags}
	s, ok := r.shapes.get(k)
	if !ok {
		if r.work <= 0 {
			r.short = true
			return &shapeOutline{}
		}
		o, adv, work := f.glyph(id, flags)
		r.work -= 32 * int64(len(o.pts)+work)
		s = &shapeOutline{o: *o, advance: adv}
		s.measure()
		r.shapes.put(k, s, s.size())
	}
	return s
}

func (r *Renderer) drawing(text string) *shapeOutline {
	k := shapeKey{drawing: text}
	s, ok := r.shapes.get(k)
	if !ok {
		r.work -= 16 * int64(len(text))
		if o, box, good := parseDrawing(text, maxDrawing); good {
			if box.empty() {
				box = rect{}
			}
			s = &shapeOutline{o: *o, advance: box.x1 - box.x0, asc: box.y1 - box.y0}
			s.measure()
			r.shapes.put(k, s, s.size()+len(text))
		} else {
			r.shapes.put(k, nil, len(text))
		}
	}
	return s
}

func (r *Renderer) border(of *shapeOutline, bx, by int32, sx, sy int) *shapeOutline {
	k := shapeKey{of: of, bx: bx, by: by, sx: sx, sy: sy}
	s, ok := r.shapes.get(k)
	if !ok {
		s = &shapeOutline{}
		if r.work <= 0 {
			r.short = true
			return s
		}
		if !of.o.empty() {
			r.work -= 8 * int64(len(of.o.pts))
			if src, ok := of.o.scalePow2(sx, sy); ok {
				limit := int(min(max(r.work/64, 0), maxStroke))
				a, b, n, ok := src.stroke(bx*strokePrecision, by*strokePrecision, strokePrecision, limit)
				r.work -= 64 * int64(n)
				if ok {
					s.o, s.inner = *a, b
				} else if n >= limit && limit < maxStroke {
					r.short = true
					return s
				}
			}
		}
		s.measure()
		r.shapes.put(k, s, s.size())
	}
	return s
}

// square is the outline of an opaque box.
var square = func() *shapeOutline {
	s := &shapeOutline{}
	s.o.addRect(0, 0, 64, 64)
	s.measure()
	return s
}()

const (
	subpixelOrder   = 3 // pictures are kept at eighths of a pixel
	positionError   = 8 // in 64ths of a pixel
	strokePrecision = 16
	maxPerspective  = 16
	blurPrecision   = 1.0 / 256

	maxDrawing = 1 << 17 // points
	maxStroke  = 1 << 20
)

// bitmapKey names a picture of an outline by its transform, so coarse that
// the differences can't be seen.
type bitmapKey struct {
	of   *shapeOutline
	ox   int8
	oy   int8
	m    [3][2]int32
	clip image.Rectangle // empty: all of it
}

// sharedOffset is the fraction that the first letter of a run is moved by.
// The others move as far, which keeps the distances between them.
type sharedOffset struct {
	dvec
	set bool
}

// quantize finds the key of an outline under m, and the pixel it goes to.
func (k *bitmapKey) quantize(m *mat3, off *sharedOffset) (image.Point, bool) {
	const far = 1000000
	b := k.of.box
	x0, y0 := (float64(b.x0)+float64(b.x1))/2, (float64(b.y0)+float64(b.y1))/2
	dx, dy := (float64(b.x1)-float64(b.x0))/2+64, (float64(b.y1)-float64(b.y0))/2+64
	// Both coordinates from the middle of the outline.
	for i := range m {
		m[i][2] += m[i][0]*x0 + m[i][1]*y0
	}
	if !(m[2][2] > 0) {
		return image.Point{}, false
	}
	w := 1 / m[2][2]
	center := [2]float64{m[0][2] * w, m[1][2] * w}
	for i := range 2 {
		for j := range 2 {
			m[i][j] -= m[2][j] * center[i]
		}
	}
	var delta [2]float64
	if off.set {
		delta = [2]float64{off.x, off.y}
	}
	var q [2]int32
	for i := range q {
		center[i] = center[i]/(64>>subpixelOrder) - delta[i]
		if !(math.Abs(center[i]) < far) {
			return image.Point{}, false
		}
		q[i] = round(center[i])
	}
	z0 := m[2][2] - math.Abs(m[2][0])*dx - math.Abs(m[2][1])*dy
	w = 1.0 / positionError / max(z0, m[2][2]/maxPerspective)
	mul := [2]float64{dx * w, dy * w}
	for i := range 2 {
		for j := range 2 {
			v := m[i][j] * mul[j]
			if !(math.Abs(v) < far) {
				return image.Point{}, false
			}
			k.m[i][j] = round(v)
		}
	}
	w = positionError * k.reach()
	for j := range 2 {
		v := m[2][j] * mul[j] * w
		if !(math.Abs(v) < far) {
			return image.Point{}, false
		}
		k.m[2][j] = round(v)
	}
	if !off.set {
		*off = sharedOffset{dvec{center[0] - float64(q[0]), center[1] - float64(q[1])}, true}
	}
	const mask = 1<<subpixelOrder - 1
	k.ox, k.oy = int8(q[0]&mask), int8(q[1]&mask)
	return image.Pt(int(q[0]>>subpixelOrder), int(q[1]>>subpixelOrder)), true
}

func (k *bitmapKey) reach() float64 {
	abs := func(v int32) int32 { return max(v, -v) }
	return float64(max(abs(k.m[0][0])+abs(k.m[0][1]), abs(k.m[1][0])+abs(k.m[1][1])))
}

// matrix is the transform that the key stands for.
func (k *bitmapKey) matrix() *mat3 {
	b := k.of.box
	x0, y0 := (float64(b.x0)+float64(b.x1))/2, (float64(b.y0)+float64(b.y1))/2
	dx, dy := (float64(b.x1)-float64(b.x0))/2+64, (float64(b.y1)-float64(b.y0))/2+64
	q := [2]float64{positionError / dx, positionError / dy}
	var m mat3
	for i := range 2 {
		for j := range 2 {
			m[i][j] = float64(k.m[i][j]) * q[j]
		}
	}
	if r := k.reach(); r > 0 {
		for j := range 2 {
			m[2][j] = float64(k.m[2][j]) * q[j] / positionError / r
		}
	}
	m[2][2] = min(1+math.Abs(m[2][0])*dx+math.Abs(m[2][1])*dy, maxPerspective)
	for i, c := range [2]float64{float64(k.ox) * (64 >> subpixelOrder), float64(k.oy) * (64 >> subpixelOrder)} {
		for j := range 3 {
			m[i][j] += m[2][j] * c
		}
	}
	for i := range 3 {
		m[i][2] -= m[i][0]*x0 + m[i][1]*y0
	}
	return &m
}

// extent is where the picture's pixels are.
func (k *bitmapKey) extent(m *mat3) rect {
	r := emptyRect()
	add := func(p []vec) {
		for _, p := range p {
			px, py := float64(p.x), float64(p.y)
			w := 1 / max(m[2][0]*px+m[2][1]*py+m[2][2], 0.1)
			r.add(vec{round((m[0][0]*px + m[0][1]*py + m[0][2]) * w), round((m[1][0]*px + m[1][1]*py + m[1][2]) * w)})
		}
	}
	if b := k.of.box; m[2][0] == 0 && m[2][1] == 0 {
		add([]vec{{b.x0, b.y0}, {b.x1, b.y0}, {b.x0, b.y1}, {b.x1, b.y1}})
		return r
	}
	add(k.of.o.pts)
	if k.of.inner != nil {
		add(k.of.inner.pts)
	}
	return r
}

func pixels(r rect) image.Rectangle {
	return image.Rect(int(r.x0-1)>>6, int(r.y0-1)>>6, int(r.x1+127)>>6, int(r.y1+127)>>6)
}

// clipStep keeps clips at round numbers, so that what moves slowly finds its
// picture again.
const clipStep = 256

// bitmap makes or finds the picture of k, to be shown at pos. Of a picture
// larger than what can be seen, only the part in view is made.
func (r *Renderer) bitmap(k bitmapKey, pos image.Point, view image.Rectangle) *bitmap {
	m := k.matrix()
	if (m[2][0] != 0 || m[2][1] != 0) && !r.walk(k.of) {
		return nil
	}
	all := pixels(k.extent(m))
	if all.Dx() > 2*view.Dx() || all.Dy() > 2*view.Dy() {
		v := view.Sub(pos)
		v.Min.X, v.Min.Y = v.Min.X&^(clipStep-1), v.Min.Y&^(clipStep-1)
		v.Max.X, v.Max.Y = (v.Max.X+clipStep-1)&^(clipStep-1), (v.Max.Y+clipStep-1)&^(clipStep-1)
		if k.clip = all.Intersect(v); k.clip.Empty() {
			return nil
		}
		all = k.clip
	}
	b, ok := r.bitmaps.get(k)
	if ok {
		return b
	}
	r.work -= 32 * int64(len(k.of.o.pts))
	if !r.spend(all.Dx(), all.Dy(), 2) {
		return nil
	}
	b = newBitmap(all.Min.X, all.Min.Y, all.Dx(), all.Dy())
	if !r.fill(b, &k.of.o, m, false) || k.of.inner != nil && !r.fill(b, k.of.inner, m, true) {
		b = nil
	}
	if b == nil {
		if !r.short {
			r.bitmaps.put(k, nil, 0)
		}
		return nil
	}
	r.bitmaps.put(k, b, len(b.pix))
	return b
}

// walk takes the work of going over the points of an outline once, which is
// done for a letter even if its picture is there.
func (r *Renderer) walk(s *shapeOutline) bool {
	n := len(s.o.pts)
	if s.inner != nil {
		n += len(s.inner.pts)
	}
	if r.work -= 4 * int64(n); r.work < 0 {
		r.short = true
		return false
	}
	return true
}

// spend takes the work of passes over a picture from what Render may do. It
// is false if that isn't enough.
func (r *Renderer) spend(w, h, passes int) bool {
	if w <= 0 || h <= 0 || w > maxBitmap || h > maxBitmap || int64(w)*int64(h) > maxBitmap {
		return false
	}
	n := int64(w) * int64(h) * int64(passes)
	if n > r.work {
		r.short = true
		return false
	}
	r.work -= n
	return true
}

// maxBitmap bounds the pixels of one picture.
const maxBitmap = 1 << 26

// fill draws an outline into b, or with over what b doesn't have yet.
func (r *Renderer) fill(b *bitmap, o *outline, m *mat3, over bool) bool {
	t, ok := o.transform(m)
	if !ok {
		return false
	}
	// Long edges take longer, and a shape can have thousands.
	edges, last := int64(0), vec{}
	for _, p := range t.pts {
		dx, dy := int(p.x)-int(last.x), int(p.y)-int(last.y)
		edges += int64(min(max(dx, -dx)>>6, b.w) + min(max(dy, -dy)>>6, b.h))
		last = p
	}
	if r.work -= 8 * edges; r.work < 0 {
		r.short = true
		return false
	}
	r.path.Reset()
	t.path(&r.path)
	area := image.Rect(b.x, b.y, b.x+b.w, b.y+b.h)
	r.mask = r.raster.RasterizeClip(r.mask, &r.path, gfx.Identity, 0.1, area)
	if r.mask == nil {
		return true
	}
	s := r.mask
	b.overlap(&bitmap{x: s.X, y: s.Y, w: s.Stride, h: s.H, pix: s.Pix}, 0, 0, func(d, s []uint8) {
		if !over {
			copy(d, s)
			return
		}
		s = s[:len(d)]
		for i, v := range s {
			d[i] = max(d[i], v)
		}
	})
	return true
}

// filter is what is done to the picture of a run.
type filter struct {
	flags            uint8
	be               int32
	blurX, blurY     int32
	shadowX, shadowY int32
}

const (
	hasBorder = 1 << iota
	opaqueBox
	hasShadow
	fillInBorder // the border goes on under the letters
	fillInShadow
)

type bitmapRef struct {
	b, edge   *bitmap
	pos, pos2 image.Point
}

// run is a stretch of text of one look.
type run struct {
	c      [4]uint32
	effect effect
	sweep  int32
	left   int32 // the leftmost point
	begun  bool  // a letter with a picture was added
	f      filter
	refs   []bitmapRef
	x, y   int
	pic    *picture
}

// picture is a run's letters, border and shadow. What there is none of is
// nil.
type picture struct {
	fill, edge, shadow *bitmap
}

func quantizeBlur(radius float64) (q, mask int32) {
	radius *= 64 * blurPrecision / positionError
	_, ord := math.Frexp((1 + radius) * (positionError / 2))
	return round(math.Log1p(radius) / blurPrecision), 1<<min(ord, 20) - 1
}

func blurVariance(q int32) float64 {
	s := math.Expm1(blurPrecision*float64(q)) / (64 * blurPrecision / positionError)
	return s * s
}

func (g *glyph) filterFlags() uint8 {
	var f uint8
	box := g.border == 3
	if box {
		f |= opaqueBox
	}
	if g.borderX != 0 || g.borderY != 0 {
		f |= hasBorder
	}
	if g.shadowX != 0 || g.shadowY != 0 {
		f |= hasShadow
		if g.effect == karaokeFill || g.effect == karaokeEdge || g.clear0 != 0xff || box {
			f |= fillInShadow
		}
		if f&(hasBorder|fillInShadow) == 0 {
			f &^= hasShadow
		}
	}
	if f&hasBorder != 0 && g.clear0 == 0 && g.clear1 == 0 && g.fade == 0 || box {
		f |= fillInBorder
	}
	return f
}

// matrix is how a letter is turned and where it goes.
func (l *layout) matrix(g *glyph) *mat3 {
	const rad = math.Pi / 180
	sx, cx := math.Sincos(rad * g.frx)
	sy, cy := math.Sincos(rad * g.fry)
	sz, cz := math.Sincos(rad * g.frz)
	sx, sz = -sx, -sz
	fax, fay := g.fax*g.scaleX/g.scaleY, g.fay*g.scaleY/g.scaleX
	shx, shy := float64(g.shift.x), float64(g.shift.y)
	x1 := [3]float64{1, fax, shx + float64(g.asc)*fax}
	y1 := [3]float64{fay, 1, shy}
	dist := 20000 * l.soft.y
	par := l.r.par
	ox, oy := float64(g.pos.x)-shx*par, float64(g.pos.y)-shy
	var m mat3
	for i := range 3 {
		x2, y2 := x1[i]*cz-y1[i]*sz, x1[i]*sz+y1[i]*cz
		y3, z3 := y2*cx, y2*sx
		x4, z4 := x2*cy-z3*sy, x2*sy+z3*cy
		if i == 2 {
			z4 += dist
		}
		m[0][i] = z4*ox + x4*dist*par
		m[1][i] = z4*oy + y3*dist
		m[2][i] = z4
	}
	return &m
}

// add draws a letter and its border into the run.
func (l *layout) add(rn *run, g *glyph, off *sharedOffset, view image.Rectangle) {
	if g.shape == nil || g.r == '\n' || g.r == 0 || g.skip {
		return
	}
	m1 := l.matrix(g)
	var m2 mat3
	for i := range m2 {
		m2[i][0] = m1[i][0] * g.zoom.x
		m2[i][1] = m1[i][1] * g.zoom.y
		m2[i][2] = m1[i][1]*g.off.y + m1[i][2]
	}
	if g.effect == karaokeFill && l.r.walk(g.shape) {
		rn.left = g.shape.o.minX(&m2, rn.left)
	}
	// A blank, such as a space, moves nothing.
	off.set = rn.begun
	m := m2
	k := bitmapKey{of: g.shape}
	pos, ok := k.quantize(&m, off)
	if !ok {
		return
	}
	ref := bitmapRef{b: l.r.bitmap(k, pos, view), pos: pos, pos2: pos}
	if k, m, ok := l.edgeKey(rn, g, m1, &m2, &m); ok {
		if k.of == g.shape {
			ref.edge = ref.b
		} else if p, ok := k.quantize(m, off); ok {
			ref.pos2 = p
			ref.edge = l.r.bitmap(k, p, view)
		}
	}
	if ref.b == nil && ref.edge == nil {
		return
	}
	rn.begun = true
	// Letters that come near the eye can be thousands of pixels away. With
	// those, the run's picture would be too large to make.
	near := image.Rectangle{Min: view.Min.Sub(view.Size()), Max: view.Max.Add(view.Size())}
	if ref.b != nil && !ref.b.bounds().Add(ref.pos).Overlaps(near) {
		ref.b = nil
	}
	if ref.edge != nil && !ref.edge.bounds().Add(ref.pos2).Overlaps(near) {
		ref.edge = nil
	}
	if ref.b == nil && ref.edge == nil {
		return
	}
	if ref.b == nil {
		ref.pos = ref.pos2
	} else if ref.edge == nil {
		ref.pos2 = ref.pos
	}
	if len(rn.refs) == 0 {
		rn.x, rn.y = ref.pos.X, ref.pos.Y
	}
	rn.x, rn.y = min(rn.x, ref.pos.X), min(rn.y, ref.pos.Y)
	rn.refs = append(rn.refs, ref)
}

// edgeKey finds the border of a letter. m1 is the letter's place, m2 that
// with its size, and m the same around the letter's middle.
func (l *layout) edgeKey(rn *run, g *glyph, m1, m2, m *mat3) (k bitmapKey, out *mat3, ok bool) {
	out = &mat3{}
	par := l.r.par
	if rn.f.flags&opaqueBox != 0 {
		if rn.f.flags&(hasBorder|hasShadow) == 0 {
			return k, nil, false
		}
		// VSFilter scales the box twice, so libass does.
		sx, sy := g.scaleX*g.fix, g.scaleY*g.fix
		bx := max(64*g.borderX*l.edge.x/par*sx, 64)
		by := max(64*g.borderY*l.edge.y*sy, 64)
		w := (float64(g.spacing6+g.advance.x)*sx + 2*bx) / 64
		h := (float64(g.asc+g.desc)*sy + 2*by) / 64
		oy := -by - float64(g.asc)
		for i := range out {
			out[i][0] = m1[i][0] * w
			out[i][1] = m1[i][1] * h
			out[i][2] = m1[i][0]*-bx + m1[i][1]*oy + m1[i][2]
		}
		return bitmapKey{of: square}, out, true
	}
	if rn.f.flags&hasBorder == 0 {
		return k, nil, false
	}
	bx := 64 * l.edge.x * g.borderX / g.zoom.x / par
	by := 64 * l.edge.y * g.borderY / g.zoom.y
	b := g.shape.box
	dx, dy := (float64(b.x1)-float64(b.x0))/2+bx+64, (float64(b.y1)-float64(b.y0))/2+by+64
	abs := math.Abs
	mxx, mxy, myx, myy := abs(m[0][0]), abs(m[0][1]), abs(m[1][0]), abs(m[1][1])
	mzx, mzy := abs(m[2][0]), abs(m[2][1])
	w := 1 / max(m[2][2]-mzx*dx-mzy*dy, m[2][2]/maxPerspective)
	rz := max(mxx*dx+mxy*dy, myx*dx+myy*dy) * w
	w *= strokePrecision / positionError
	_, ex := math.Frexp(w * (max(mxx, myx) + mzx*rz))
	_, ey := math.Frexp(w * (max(mxy, myy) + mzy*rz))
	bx, by = math.Ldexp(bx, ex), math.Ldexp(by, ey)
	if !(bx < outlineMax && by < outlineMax) {
		return k, nil, false
	}
	qx, qy := round(bx/strokePrecision), round(by/strokePrecision)
	if qx == 0 && qy == 0 {
		return bitmapKey{of: g.shape}, nil, true
	}
	for i := range out {
		out[i][0] = math.Ldexp(m2[i][0], -ex)
		out[i][1] = math.Ldexp(m2[i][1], -ey)
		out[i][2] = m2[i][2]
	}
	return bitmapKey{of: l.r.border(g.shape, qx, qy, ex, ey)}, out, true
}

// bePad is how far n box blurs reach, as libass' ass_be_padding.
func bePad(n int32) int {
	switch {
	case n <= 3:
		return int(n)
	case n <= 7:
		return 4
	}
	return 5
}

// draw makes the runs of the text, whose origin is at x, y.
func (l *layout) draw(x, y float64) []run {
	r := l.r
	x *= r.par
	runs := r.runs[:0]
	fresh := true
	var off sharedOffset
	var view image.Rectangle
	for i := range l.g {
		g := &l.g[i]
		if g.run {
			fresh = true
		}
		if g.skip {
			continue
		}
		for ; g != nil; g = g.next {
			if fresh {
				fresh = false
				off = sharedOffset{}
				rn := run{c: g.c, effect: g.effect, sweep: g.effectTime, left: outlineMax}
				rn.f.flags = g.filterFlags()
				rn.f.be = g.be
				scale := 2 / math.Sqrt(math.Log(256))
				var mx, my int32
				rn.f.blurX, mx = quantizeBlur(g.blur * l.soft.x * scale)
				rn.f.blurY, my = quantizeBlur(g.blur * l.soft.y * scale)
				view = image.Rectangle{Max: r.size}
				if rn.f.flags&hasShadow != 0 {
					rn.f.shadowX = (d6(g.shadowX*l.edge.x) + mx>>1) &^ mx
					rn.f.shadowY = (d6(g.shadowY*l.edge.y) + my>>1) &^ my
					view = view.Union(view.Sub(image.Pt(int(rn.f.shadowX>>6), int(rn.f.shadowY>>6))))
				}
				bx, by := bestBlur(blurVariance(rn.f.blurX)), bestBlur(blurVariance(rn.f.blurY))
				pad := bePad(rn.f.be) + int(rn.f.be) + 2
				view.Min = view.Min.Sub(image.Pt(bx.grow()+pad, by.grow()+pad))
				view.Max = view.Max.Add(image.Pt(bx.grow()+pad, by.grow()+pad))
				runs = append(runs, rn)
			}
			g.pos.x = d6(x + fromD6(g.pos.x)*r.par)
			g.pos.y += d6(y)
			l.add(&runs[len(runs)-1], g, &off, view)
		}
	}
	r.runs = runs
	for i := range runs {
		rn := &runs[i]
		if len(rn.refs) == 0 {
			continue
		}
		if rn.effect == karaokeFill {
			rn.sweep = int32(math.Round(fromD6(rn.left) + fromD6(rn.sweep)*r.par))
		}
		if !rn.visible() {
			continue
		}
		o := image.Pt(rn.x, rn.y)
		for j := range rn.refs {
			rn.refs[j].pos = rn.refs[j].pos.Sub(o)
			rn.refs[j].pos2 = rn.refs[j].pos2.Sub(o)
		}
		rn.pic = r.compose(rn, o)
	}
	return runs
}

// visible is false if every colour is transparent.
func (r *run) visible() bool {
	c := r.c[0] & r.c[1]
	if r.effect == noEffect {
		c = r.c[0]
	}
	return c&r.c[2]&r.c[3]&0xff != 0xff
}

// compose puts a run's letters together and blurs them.
func (r *Renderer) compose(rn *run, at image.Point) *picture {
	key := r.key[:0]
	f := rn.f
	for _, v := range [...]int32{int32(f.flags), f.be, f.blurX, f.blurY, f.shadowX, f.shadowY} {
		key = binary.LittleEndian.AppendUint32(key, uint32(v))
	}
	id := func(b *bitmap) uint64 {
		if b == nil {
			return 0
		}
		if b.id == 0 {
			r.ids++
			b.id = r.ids
		}
		return b.id
	}
	var all, edges image.Rectangle
	n, ne := 0, 0
	var sum, sumEdge int64 // pixels to put together: letters can overlap
	for _, f := range rn.refs {
		key = binary.LittleEndian.AppendUint64(key, id(f.b))
		key = binary.LittleEndian.AppendUint64(key, id(f.edge))
		for _, v := range [...]int{f.pos.X, f.pos.Y, f.pos2.X, f.pos2.Y} {
			key = binary.LittleEndian.AppendUint32(key, uint32(int32(v)))
		}
		if f.b != nil {
			all = all.Union(f.b.bounds().Add(f.pos))
			n++
			sum += int64(len(f.b.pix))
		}
		if f.edge != nil {
			edges = edges.Union(f.edge.bounds().Add(f.pos2))
			ne++
			sumEdge += int64(len(f.edge.pix))
		}
	}
	r.key = key
	if p, ok := r.pictures.get(string(key)); ok {
		return p
	}
	rx, ry := blurVariance(f.blurX), blurVariance(f.blurY)
	blurs := rx > 0.001 || ry > 0.001
	bx, by := bestBlur(rx), bestBlur(ry)
	pad := bePad(f.be)
	join := func(box image.Rectangle, n int, sum int64, edge bool) *bitmap {
		if n == 0 {
			return nil
		}
		if sum > r.work {
			r.short = true
			return nil
		}
		r.work -= sum
		if w, h := box.Dx()+2*pad, box.Dy()+2*pad; !r.spend(w, h, 3+2*int(f.be)) || blurs && !r.spend(bx.blurred(w), by.blurred(h), 5) {
			return nil
		}
		d := newBitmap(box.Min.X-pad, box.Min.Y-pad, box.Dx()+2*pad, box.Dy()+2*pad)
		for _, f := range rn.refs {
			if edge && f.edge != nil {
				d.add(f.edge, f.pos2.X, f.pos2.Y)
			} else if !edge && f.b != nil {
				d.add(f.b, f.pos.X, f.pos.Y)
			}
		}
		return d
	}
	short := r.short
	r.short = false
	p := &picture{fill: join(all, n, sum, false), edge: join(edges, ne, sumEdge, true)}
	blur := func(b *bitmap) {
		if b != nil {
			if blurs {
				b.gaussian(rx, ry, maxBitmap, &r.planes)
			}
			b.box(int(f.be))
		}
	}
	if f.flags&hasBorder == 0 || f.flags&opaqueBox != 0 {
		blur(p.fill)
	}
	blur(p.edge)
	fix := func(b *bitmap) {
		if b != nil && p.fill != nil {
			b.fixOutline(p.fill)
		}
	}
	clone := func(b *bitmap) *bitmap {
		if b == nil {
			return nil
		}
		return b.clone()
	}
	if f.flags&(fillInBorder|fillInShadow) == 0 {
		fix(p.edge)
	}
	if f.flags&hasShadow != 0 {
		switch {
		case f.flags&hasBorder != 0:
			p.shadow = clone(p.edge)
			if f.flags&fillInBorder != 0 && f.flags&fillInShadow == 0 {
				fix(p.shadow)
			}
		case f.flags&opaqueBox != 0:
			p.shadow, p.edge = p.edge, nil
		default:
			p.shadow = clone(p.fill)
		}
		if s := p.shadow; s != nil {
			s.x += int(f.shadowX >> 6)
			s.y += int(f.shadowY >> 6)
			s.shift(int(f.shadowX&63), int(f.shadowY&63))
		}
	}
	if f.flags&fillInShadow != 0 && f.flags&fillInBorder == 0 {
		fix(p.edge)
	}
	if !r.short {
		size := 0
		for _, b := range [...]*bitmap{p.fill, p.edge, p.shadow} {
			if b != nil {
				size += len(b.pix)
			}
		}
		r.pictures.put(string(key), p, size+len(key))
	}
	r.short = r.short || short
	return p
}

// clipper cuts layers to what an event may cover.
type clipper struct {
	r       *Renderer
	rects   []image.Rectangle
	mask    *bitmap // nil: none
	at      image.Point
	inverse bool
	d       *drawn // gets the layers
	over    bool   // some of them had no room
}

func colour(c uint32) color.NRGBA {
	return color.NRGBA{R: uint8(c >> 24), G: uint8(c >> 16), B: uint8(c >> 8), A: 255 - uint8(c)}
}

// put adds a bitmap in the colour c0 left of split and c1 right of it.
func (k *clipper) put(b *bitmap, x, y int, c0, c1 uint32, split int) {
	if b == nil || b.w == 0 {
		return
	}
	area := b.bounds().Add(image.Pt(x, y))
	for _, r := range k.rects {
		r = r.Intersect(area)
		if r.Empty() {
			continue
		}
		s := min(max(split, r.Min.X), r.Max.X)
		k.layer(b, area.Min, image.Rect(r.Min.X, r.Min.Y, s, r.Max.Y), c0)
		k.layer(b, area.Min, image.Rect(s, r.Min.Y, r.Max.X, r.Max.Y), c1)
	}
}

func (k *clipper) layer(b *bitmap, at image.Point, r image.Rectangle, c uint32) {
	if c&0xff == 0xff {
		return
	}
	if k.mask != nil && !k.inverse {
		r = r.Intersect(k.mask.bounds().Add(k.at))
	}
	if r.Empty() {
		return
	}
	o := (r.Min.Y-at.Y)*b.w + r.Min.X - at.X
	m := &gfx.Mask{Pix: b.pix[o : o+(r.Dy()-1)*b.w+r.Dx()], Stride: b.w, W: r.Dx(), H: r.Dy()}
	if k.mask != nil {
		if !k.r.spend(m.W, m.H, 2) {
			return
		}
		d := newBitmap(r.Min.X, r.Min.Y, m.W, m.H)
		for y := range m.H {
			copy(d.pix[y*d.w:][:d.w], m.Pix[y*m.Stride:])
		}
		d.clip(k.mask, k.at, k.inverse)
		m = &gfx.Mask{Pix: d.pix, Stride: d.w, W: d.w, H: d.h}
		b = d
	}
	if !k.r.held.take(k.d, b) {
		k.over = true
		return
	}
	k.d.layers = append(k.d.layers, Layer{Mask: m, X: r.Min.X, Y: r.Min.Y, Color: colour(c)})
}
