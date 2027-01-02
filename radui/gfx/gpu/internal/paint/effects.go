package paint

import (
	"image"
	"math"

	blurcore "git.radon.win/radon/radgo/internal/blur"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// Shadows, blurs, colour filters and backdrop filters have the looks of
// gfx.Surface and are made of passes of the shader Effects, each of which
// draws a rectangle of a borrowed texture from another one. A texture here
// is a target whose box says which device pixels it holds (or which of the
// blocks that a large blur averages first).

// The words of a pass, as shaders/effects.frag reads them: the pass and
// its bits; the device pixel of the target's first; the source (see
// source); then what belongs to the pass.
const (
	gatherPass = iota
	enlargePass
	matrixPass
)

const (
	mirroredBit = 1 << iota
	alphaBit
	tintedBit
	overBit
	keepClearBit
)

// source is what a pass reads: q's pixel is that of the texture at
// q-shift, where in.box holds it, and q lies in domain. Outside it is
// transparent.
type source struct {
	in     target
	domain image.Rectangle
	mirror bool // domain goes on mirrored for pad pixels
	pad    int
	shift  image.Point
	alpha  bool // take the alpha for all channels
}

func sourceOf(t target) source { return source{in: t, domain: t.box} }

func point(p image.Point) (uint32, uint32) { return uint32(int32(p.X)), uint32(int32(p.Y)) }

func appendPoint(w []uint32, p ...image.Point) []uint32 {
	for _, q := range p {
		x, y := point(q)
		w = append(w, x, y)
	}
	return w
}

// effect draws box of a new texture with one pass. under is the input that
// a shadow goes below. The words of the pass itself are more.
func (c *Canvas) effect(box image.Rectangle, s source, under device.Texture, pass, bits uint32, more []uint32) (target, bool) {
	if c.err != nil {
		return target{}, false
	}
	x, err := c.borrow(box.Dx(), box.Dy())
	if err != nil {
		c.fail(err)
		return target{}, false
	}
	if s.mirror {
		bits |= mirroredBit
	}
	if s.alpha {
		bits |= alphaBit
	}
	w := append(c.words[:0], pass, bits)
	w = appendPoint(w, box.Min, s.domain.Min, s.domain.Max, s.in.box.Min, s.in.box.Max, s.shift)
	w = append(append(w, uint32(s.pad)), more...)
	c.words = w
	at := device.Add(&c.f.Paints, w...)
	n := c.f.Instances.Len() / device.InstanceSize
	device.Add(&c.f.Instances, device.Instance{X1: int16(box.Dx()), Y1: int16(box.Dy()), Paint: uint32(at)})
	p := c.f.Pass(x, device.Discard, [4]float32{})
	d := device.Draw{Shader: device.Effects, Blend: device.Replace, Clip: image.Rectangle{Max: box.Size()}, First: n, Count: 1}
	d.Textures[device.Image], d.Textures[device.Below] = s.in.texture, under
	p.Draws = append(p.Draws, d)
	c.draws++
	c.pass = nil // nothing else goes into this one
	return target{texture: x, box: box, filled: true}, true
}

// gather averages blocks of f x f pixels, the first of which begins at
// anchor, or with weights convolves the pixels in the direction dir.
func (c *Canvas) gather(box image.Rectangle, s source, f int, weights []float32, dir, anchor image.Point) (target, bool) {
	more := []uint32{uint32(f), uint32(len(weights))}
	more = appendPoint(more, dir, anchor)
	if len(weights) > 0 {
		// Whole numbers that add up to 1<<24, so that all cards come to
		// the same sums.
		first, rest := len(more), 1<<24
		for _, v := range weights {
			n := uint32(float64(v)*(1<<24) + 0.5)
			more, rest = append(more, n), rest-int(n)
		}
		more[first+len(weights)/2] += uint32(rest)
	}
	return c.effect(box, s, nil, gatherPass, 0, more)
}

// finish is what a shadow gets when it is blurred: its colour, and maybe
// the input on top.
type finish struct {
	colour uint32 // premultiplied
	under  target // no texture: nothing
}

// enlarge scales s, whose pixels are blocks of f x f from anchor on, back
// up to box. With f = 1 it copies.
func (c *Canvas) enlarge(box image.Rectangle, s source, f int, anchor image.Point, end *finish) (target, bool) {
	var fin finish
	var bits uint32
	if end != nil {
		fin, bits = *end, tintedBit
		if fin.under.texture != nil {
			bits |= overBit
		}
	}
	more := appendPoint([]uint32{uint32(f)}, anchor)
	more = append(more, fin.colour)
	more = appendPoint(more, fin.under.box.Min, fin.under.box.Max)
	return c.effect(box, s, fin.under.texture, enlargePass, bits, more)
}

// matrices runs colour matrices, one after the other, on each pixel of s.
func (c *Canvas) matrices(box image.Rectangle, s source, steps []gfx.FilterStep) (target, bool) {
	bits := uint32(keepClearBit) // transparent pixels stay transparent
	more := []uint32{uint32(len(steps))}
	for _, x := range steps {
		if x.Matrix[19] > 0 {
			bits = 0
		}
		for _, v := range x.Matrix {
			// float32 must not make infinities of huge entries. Results
			// are clamped, so only where huge terms should cancel out
			// does this come out other than on a Surface.
			const most = 1e12
			more = append(more, math.Float32bits(float32(max(-most, min(v, most)))))
		}
	}
	return c.effect(box, s, nil, matrixPass, bits, more)
}

// support returns how far a blur of sigma reads from a pixel at most.
func support(sigma float64) int {
	return max(reach(blurcore.Kernel(sigma, false)), reach(blurcore.Exact(sigma)))
}

// reach is support for weights on blocks of f x f pixels: a pixel of a
// blur that averages blocks first samples two, which take in whole ones.
func reach(f int, weights []float32) int {
	r := len(weights) / 2
	if f > 1 {
		r = (r + 2) * f
	}
	return r
}

// farthest returns how far from where they show the steps read.
func farthest(steps []gfx.FilterStep) int {
	far := 0
	for _, x := range steps {
		if x.Matrix == nil {
			far += support(x.Sigma)
		}
		if x.Shadow {
			far += max(x.Offset.X, -x.Offset.X, x.Offset.Y, -x.Offset.Y)
		}
	}
	return far
}

// reached returns around what the steps can make something of a layer on
// which only r has been drawn. It reports false if one of them makes
// something of nothing.
func reached(steps []gfx.FilterStep, r image.Rectangle) (image.Rectangle, bool) {
	for _, x := range steps {
		switch {
		case x.Matrix != nil:
			if x.Matrix[19] > 0 {
				return r, false
			}
		case r.Empty():
		case x.Shadow:
			r = r.Union(r.Add(x.Offset).Inset(-support(x.Sigma)))
		default:
			r = r.Inset(-support(x.Sigma))
		}
	}
	return r, true
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b < 0 {
		q--
	}
	return q
}

// cells returns the blocks of f x f pixels, counted from pixel 0, that
// scaling back up samples for the pixels of r.
func cells(r image.Rectangle, f int) image.Rectangle {
	first := func(x int) int { return floorDiv(2*x+1-f, 2*f) }
	n := min(f, 2) // at full size a pixel is its block
	return image.Rect(first(r.Min.X), first(r.Min.Y), first(r.Max.X-1)+n, first(r.Max.Y-1)+n)
}

// some keeps a box that nothing is in from having no pixels.
func some(r image.Rectangle, at image.Point) image.Rectangle {
	if r.Empty() {
		return image.Rectangle{at, at.Add(image.Pt(1, 1))}
	}
	return r
}

// blurred returns box of s, blurred with a Gaussian of standard deviation
// sigma about as gfx's blurPix does it, and then finished. anchor is a corner
// of the blocks that large blurs average first. It must not move with the
// clip, so that a part that is repainted gets the same pixels. exact is for
// what a colour matrix goes over later: see blurcore.Exact.
func (c *Canvas) blurred(box image.Rectangle, s source, sigma float64, exact bool, anchor image.Point, end *finish) (target, bool) {
	f, k := blurcore.Kernel(sigma, false)
	if exact {
		f, k = blurcore.Exact(sigma)
	}
	r := len(k) / 2
	across, down := image.Pt(1, 0), image.Pt(0, 1)
	// What can be other than transparent.
	foot := s.in.box.Add(s.shift).Intersect(s.domain)
	if s.mirror {
		foot = s.domain
		if f > 1 {
			foot = foot.Inset(-s.pad)
		}
	}
	if f == 1 {
		rows := image.Rect(box.Min.X, max(box.Min.Y-r, foot.Min.Y), box.Max.X, min(box.Max.Y+r, foot.Max.Y))
		h, ok := c.gather(some(rows, box.Min), s, 1, k, across, image.Point{})
		if !ok {
			return h, false
		}
		defer c.release(&h)
		next := sourceOf(h)
		if s.mirror {
			// Rows beyond the edges are the rows inside, mirrored.
			next.mirror, next.pad = true, s.pad
			next.domain.Min.Y, next.domain.Max.Y = s.domain.Min.Y, s.domain.Max.Y
		}
		v, ok := c.gather(box, next, 1, k, down, image.Point{})
		if !ok || end == nil {
			return v, ok
		}
		defer c.release(&v)
		return c.enlarge(box, sourceOf(v), 1, image.Point{}, end)
	}
	// The blocks that box samples, and those that can hold something.
	blocks := cells(box.Sub(anchor), f)
	full := image.Rect(floorDiv(foot.Min.X-anchor.X, f), floorDiv(foot.Min.Y-anchor.Y, f),
		floorDiv(foot.Max.X-1-anchor.X, f)+1, floorDiv(foot.Max.Y-1-anchor.Y, f)+1)
	wide := some(blocks.Inset(-r).Intersect(full), blocks.Min)
	small, ok := c.gather(wide, s, f, nil, image.Point{}, anchor)
	if !ok {
		return small, false
	}
	defer c.release(&small)
	h, ok := c.gather(image.Rect(blocks.Min.X, wide.Min.Y, blocks.Max.X, wide.Max.Y), sourceOf(small), 1, k, across, image.Point{})
	if !ok {
		return h, false
	}
	defer c.release(&h)
	v, ok := c.gather(blocks, sourceOf(h), 1, k, down, image.Point{})
	if !ok {
		return v, false
	}
	defer c.release(&v)
	return c.enlarge(box, sourceOf(v), f, anchor, end)
}

// needs returns for each step what it must be given of buffer, and at the
// end box, so that box comes out right.
func needs(steps []gfx.FilterStep, buffer, box image.Rectangle) []image.Rectangle {
	need := make([]image.Rectangle, len(steps)+1)
	need[len(steps)] = box
	for i := len(steps) - 1; i >= 0; i-- {
		x, r := steps[i], need[i+1]
		if x.Matrix == nil {
			wide := r.Inset(-support(x.Sigma)).Intersect(buffer)
			if x.Shadow {
				// The shadow's shape, and the input above it.
				wide = wide.Sub(x.Offset).Union(r).Intersect(buffer)
			}
			r = wide
		}
		need[i] = r
	}
	return need
}

// strength returns how much steps can multiply a difference between two
// pixels that goes into them. A matrix works on colours divided by their
// alpha, and one that changes the alpha can make a colour bright that was
// next to nothing.
func strength(steps []gfx.FilterStep) float64 {
	all := 1.0
	for _, x := range steps {
		if x.Matrix == nil {
			continue
		}
		if [5]float64(x.Matrix[15:]) != [5]float64{3: 1} {
			return math.Inf(1)
		}
		most := 0.0
		for row := range 3 {
			sum := 0.0
			for _, v := range x.Matrix[5*row:][:4] {
				sum += math.Abs(float64(v))
			}
			most = max(most, sum)
		}
		all *= max(most, 1)
	}
	return all
}

// strong is the strength from which on the blurs before are exact.
const strong = 2.5

// filtered runs steps on in, which holds what needs says of buffer, and
// returns box. Outside of buffer is transparent, or with mirror, a blur
// sees buffer mirrored at its edges. in stays the caller's.
func (c *Canvas) filtered(in target, buffer image.Rectangle, mirror bool, steps []gfx.FilterStep, box image.Rectangle, anchor image.Point) (target, bool) {
	need := needs(steps, buffer, box)
	// Contrast and the like multiply differences, so the blurs before a
	// strong matrix are exact, also when it is that of a layer around this.
	around := 1.0
	for i := range c.layers {
		around *= strength(c.layers[i].steps)
	}
	exact := func(i int) bool { return around*strength(steps[i+1:]) > strong }
	cur, ok := in, true
	for i := 0; i < len(steps) && ok; {
		x, j := steps[i], i+1
		s := source{in: cur, domain: buffer}
		if x.Matrix == nil {
			s.mirror, s.pad = mirror, x.Pad
		}
		at := anchor
		if mirror {
			at = buffer.Min.Sub(image.Pt(x.Pad, x.Pad))
		}
		var out target
		switch {
		case x.Matrix != nil:
			for j < len(steps) && steps[j].Matrix != nil {
				j++
			}
			out, ok = c.matrices(need[j], s, steps[i:j])
		case x.Shadow:
			s.shift, s.alpha = x.Offset, true
			end := &finish{premultiplied(x.Color), cur}
			if x.Sigma > 0 {
				out, ok = c.blurred(need[j], s, x.Sigma, exact(i), at, end)
			} else {
				s.mirror = false
				out, ok = c.enlarge(need[j], s, 1, image.Point{}, end)
			}
		default:
			out, ok = c.blurred(need[j], s, x.Sigma, exact(i), at, nil)
		}
		if cur.texture != in.texture {
			c.release(&cur)
		}
		cur, i = out, j
	}
	return cur, ok
}

// filterLayer runs l's filter over it.
func (c *Canvas) filterLayer(l *layer) {
	// Blocks of large blurs begin where those of a Surface do when nothing
	// is clipped, wherever the clip is.
	res, ok := c.filtered(l.target, l.box, false, l.steps, l.out, image.Pt(-l.grown, -l.grown))
	if !ok {
		return
	}
	c.release(&l.target)
	l.target = res
}

// cut returns the part of r that is at most most pixels wide and high,
// with keep, which fits, in the middle.
func cut(r, keep image.Rectangle, most int) image.Rectangle {
	if r.Dx() > most {
		m := (most - keep.Dx()) / 2
		r.Min.X, r.Max.X = max(r.Min.X, keep.Min.X-m), min(r.Max.X, keep.Max.X+m)
	}
	if r.Dy() > most {
		m := (most - keep.Dy()) / 2
		r.Min.Y, r.Max.Y = max(r.Min.Y, keep.Min.Y-m), min(r.Max.Y, keep.Max.Y+m)
	}
	return r
}

// move moves a shape of runs.
func (s *shape) move(by image.Point) {
	for i := range s.runs {
		r := &s.runs[i]
		r.y, r.x0, r.x1 = r.y+int32(by.Y), r.x0+int32(by.X), r.x1+int32(by.X)
	}
	s.box = s.box.Add(by)
}

func (c *Canvas) BackdropFilter(p *gfx.Path, f gfx.Filter) {
	if p == nil || p.Empty() || c.st.clip.Empty() || !c.ready() {
		return
	}
	steps, _ := f.Steps()
	box, ok := c.ras.PathBounds(p, c.st.xf, gfx.DefaultTolerance)
	if !ok || len(steps) == 0 {
		return
	}
	t := c.target()
	box = box.Intersect(t.box)
	visible := box.Intersect(c.st.clip)
	if visible.Empty() {
		return
	}
	s := &c.shape
	s.reset()
	c.ras.Runs(p, c.st.xf, gfx.DefaultTolerance, c.base.box, visible, s.add)
	if c.st.path != nil {
		c.inner.cut(s, c.st.path)
		s = &c.inner
	}
	if s.box.Empty() {
		return
	}
	// A copy of what is there, for the filter and to put the result on by
	// the coverage.
	below := target{box: needs(steps, box, s.box)[0]}
	if c.open(t); c.err != nil {
		return
	}
	c.pass = nil
	x, err := c.borrowAs(t.texture.Format(), below.box.Dx(), below.box.Dy())
	if err != nil {
		c.fail(err)
		return
	}
	below.texture, below.filled = x, true
	defer c.release(&below)
	c.f.Copy(x, image.Point{}, t.texture, below.box.Sub(t.box.Min))
	res, ok := c.filtered(below, box, true, steps, s.box, image.Point{})
	if !ok {
		return
	}
	defer c.release(&res)
	b := brush{
		flags: device.Blit | uint32(gfx.Src)<<16, image: res.texture, at: t.box.Min.Sub(res.box.Min),
		below: x, belowAt: t.box.Min.Sub(below.box.Min),
	}
	c.draw(t, s, b, device.Composite, device.Replace)
}
