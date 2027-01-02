package paint

import (
	"encoding/binary"
	"hash/maphash"
	"image"
	"math"

	blurcore "git.radon.win/radon/radgo/internal/blur"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// A shadow is the coverage of its shape, blurred in blocks of f x f pixels
// and painted with its colour through the ordinary draw path, which scales
// the blocks back up. The blocks are counted from the whole pixel where
// the shape begins, not from the canvas's corner, so that a shadow that
// moves keeps its pixels. Blurred shapes that aren't too large are kept:
// drawing one again is a draw and no pass, also after a move by whole
// pixels, and whatever part of it is repainted.

// The most blocks each way of a shadow that is blurred as a whole and
// kept. Of a larger one only what is painted is blurred, every time.
const shadowSide = 1024

func (c *Canvas) DrawShadow(p *gfx.Path, offset gfx.Point, blur float64, col gfx.Color) {
	if p == nil || p.Empty() || !finite(offset) || !c.ready() {
		return
	}
	by := image.Pt(whole(offset.X), whole(offset.Y))
	if blur > 0 {
		sigma := min(blur/2, gfx.MaxBlurSigma)
		if f, k := blurcore.Kernel(sigma, true); k != nil {
			c.softShadow(p, by, col, sigma, f, k)
			return
		}
	}
	// Without a blur it is the shape, moved.
	s := &c.shape
	s.reset()
	if !c.ras.Runs(p, c.st.xf, gfx.DefaultTolerance, c.base.box.Sub(by), c.st.clip.Sub(by), s.add) {
		return
	}
	if col.A == 0 {
		s.reset() // which clears in some modes
	}
	s.move(by)
	c.fill(s, col)
}

// softShadow draws a blurred shadow of p, moved by by.
func (c *Canvas) softShadow(p *gfx.Path, by image.Point, col gfx.Color, sigma float64, f int, k []float32) {
	// What is far off the canvas however it is moved is left away, so
	// that sums of places can't overflow.
	box, hash, ok := c.outline(p, c.base.box.Sub(by).Inset(-1<<16), f, sigma)
	if !ok {
		return
	}
	r := len(k) / 2
	// The pixels to paint, without the offset.
	out := box.Inset(-reach(f, k)).Intersect(c.st.clip.Sub(by))
	s := &c.shape
	if out.Empty() || col.A == 0 {
		// Nothing, which clears in some modes if the path has any area.
		if _, ok := c.ras.PathBounds(p, c.st.xf, gfx.DefaultTolerance); ok {
			s.reset()
			c.fill(s, col)
		}
		return
	}
	// From here on places are counted from where the shape begins.
	anchor, out := box.Min.Add(by), out.Sub(box.Min)
	frame := image.Rect(0, 0, (box.Dx()+f-1)/f, (box.Dy()+f-1)/f)
	most := c.p.dev.Info().MaxTexture
	held, view := frame.Inset(-r), frame
	key := pictureKey{hash: hash, w: box.Dx(), h: box.Dy(), sigma: sigma}
	// A Surface cuts the shape its blur's padding outside of the canvas.
	// That shows in a filter layer, which goes on there, so the shape of
	// such a shadow is cut likewise and not kept.
	plan, _ := blurcore.New(sigma)
	edge := c.base.box.Inset(-plan.Pad)
	bounds := image.Rectangle{Max: frame.Max.Mul(f)} // where the shape is rasterized
	keep := max(held.Dx(), held.Dy()) <= min(shadowSide, most) &&
		(c.target().box.In(c.base.box) || box.Add(by).In(edge))
	if keep {
		if x := c.p.kept(c, key); x != nil {
			c.holds = x
			c.paintShadow(x.texture, held, f, anchor, x.full, out, col)
			c.holds = nil
			return
		}
	} else {
		bounds = edge.Sub(anchor)
		held = cells(out, f)
		view = cut(held.Inset(-r), held, most)
		frame = frame.Intersect(cells(bounds, f))
	}
	s.reset()
	if !c.blockRuns(f, bounds, frame, view) {
		return
	}
	if s.box.Empty() {
		c.fill(s, col)
		return
	}
	v, full, ok := c.blurShape(s, held, k)
	if !ok {
		return
	}
	defer c.release(&v)
	full = image.Rectangle{full.Min.Mul(f), full.Max.Mul(f)}
	if keep {
		c.p.keep(c, key, v.texture, held.Size(), full)
	}
	c.paintShadow(v.texture, held, f, anchor, full, out, col)
}

// blockRuns rasterizes what of c.path is in the pixels bounds and adds to
// c.shape the coverage of the blocks of f x f pixels in view, of those in
// frame: the average of their pixels, as for Runs. Rasterizing at 1/f of
// the size would be cheaper, but goes wrong where two edges cross a block,
// such as those of a thin ring.
func (c *Canvas) blockRuns(f int, bounds, frame, view image.Rectangle) bool {
	s := &c.shape
	if f == 1 {
		return c.ras.Runs(&c.path, gfx.Identity, gfx.DefaultTolerance, bounds.Intersect(frame), view, s.add)
	}
	// The sums of one row of blocks, and their averages.
	sum, avg := make([]uint32, max(frame.Dx(), 0)), make([]uint8, max(frame.Dx(), 0))
	row, n := 0, uint32(f*f)
	flush := func() {
		for i, v := range sum {
			avg[i], sum[i] = uint8((v+n/2)/n), 0
		}
		for i := 0; i < len(avg); {
			j := i + 1
			switch avg[i] {
			case 0:
			case 255:
				for j < len(avg) && avg[j] == 255 {
					j++
				}
				s.add(row, frame.Min.X+i, frame.Min.X+j, nil)
			default:
				for j < len(avg) && avg[j] != 0 && avg[j] != 255 {
					j++
				}
				s.add(row, frame.Min.X+i, frame.Min.X+j, avg[i:j])
			}
			i = j
		}
	}
	pixels := func(r image.Rectangle) image.Rectangle { return image.Rectangle{r.Min.Mul(f), r.Max.Mul(f)} }
	ok := c.ras.Runs(&c.path, gfx.Identity, gfx.DefaultTolerance, bounds.Intersect(pixels(frame)), pixels(view), func(y, x0, x1 int, cov []uint8) {
		if y/f != row {
			flush()
			row = y / f
		}
		for x := x0; x < x1; {
			i := x / f
			next := min((i+1)*f, x1)
			v := uint32(255 * (next - x))
			if cov != nil {
				v = 0
				for _, k := range cov[x-x0 : next-x0] {
					v += uint32(k)
				}
			}
			sum[i-frame.Min.X] += v
			x = next
		}
	})
	flush()
	return ok
}

// outline sets c.path to p as it lies on the canvas, counted from a whole
// pixel at its top left, in steps of 1/1024 of a pixel: shapes that
// differ by a move of whole pixels give the same path. It returns the
// pixels from there to the far side of the shape, cut to limit, and a
// hash of the path. It is false if p has no point.
//
// The shape itself lies up to sigma/128 of a pixel off, so that one that
// moves by fractions of pixels comes back to places where it was: the blur
// makes less than a level of that.
func (c *Canvas) outline(p *gfx.Path, limit image.Rectangle, f int, sigma float64) (image.Rectangle, uint64, bool) {
	lo, hi := gfx.Pt(math.Inf(1), math.Inf(1)), gfx.Pt(math.Inf(-1), math.Inf(-1))
	p.Walk(func(_ gfx.PathOp, pts []gfx.Point) {
		for _, q := range pts {
			if v := c.st.xf.Apply(q); finite(v) {
				lo = gfx.Pt(min(lo.X, v.X), min(lo.Y, v.Y))
				hi = gfx.Pt(max(hi.X, v.X), max(hi.Y, v.Y))
			}
		}
	})
	if !(lo.X <= hi.X) {
		return image.Rectangle{}, 0, false
	}
	places := 4.0 // in a pixel
	for places < 1024 && 1/places > sigma/64 {
		places *= 2
	}
	off := gfx.Pt(math.Round(lo.X*places)/places-lo.X, math.Round(lo.Y*places)/places-lo.Y)
	lo, hi = lo.Add(off), hi.Add(off)
	// What is a hair off a whole pixel, as sums of floats are, is on it.
	const step = 1.0 / 1024
	box := image.Rect(whole(math.Floor(lo.X+step/2)), whole(math.Floor(lo.Y+step/2)),
		whole(math.Ceil(hi.X-step/2)), whole(math.Ceil(hi.Y-step/2))).Intersect(limit)
	// Where blocks cross a shape's edges near their middle, scaling back up
	// is closest to the blur of full size. So move the corner from which
	// they are counted, for both sides of the shape.
	phase := func(n int) int {
		m := n % f
		if m > f/2 {
			m -= f
		}
		return (f - m) / 2
	}
	box.Min = box.Min.Sub(image.Pt(phase(box.Dx()), phase(box.Dy())))
	at := gfx.Pt(float64(box.Min.X), float64(box.Min.Y)).Sub(off)
	var h maphash.Hash
	h.SetSeed(c.p.seed)
	h.WriteByte(byte(p.Rule))
	c.path.Reset()
	c.path.Rule = p.Rule
	var b []byte
	p.Walk(func(op gfx.PathOp, pts []gfx.Point) {
		var q [3]gfx.Point
		b = append(b[:0], byte(op))
		for i, x := range pts {
			v := c.st.xf.Apply(x).Sub(at)
			q[i] = gfx.Pt(math.Round(v.X/step)*step+0, math.Round(v.Y/step)*step+0) // +0: no -0
			b = binary.LittleEndian.AppendUint64(b, math.Float64bits(q[i].X))
			b = binary.LittleEndian.AppendUint64(b, math.Float64bits(q[i].Y))
		}
		h.Write(b)
		switch op {
		case gfx.PathMoveTo:
			c.path.MoveTo(q[0].X, q[0].Y)
		case gfx.PathLineTo:
			c.path.LineTo(q[0].X, q[0].Y)
		case gfx.PathQuadTo:
			c.path.QuadTo(q[0].X, q[0].Y, q[1].X, q[1].Y)
		case gfx.PathCubicTo:
			c.path.CubicTo(q[0].X, q[0].Y, q[1].X, q[1].Y, q[2].X, q[2].Y)
		case gfx.PathClose:
			c.path.Close()
		}
	})
	return box, h.Sum64(), true
}

// blurShape returns box of the coverage s, blurred with the weights, and a
// rectangle in which the result is sure to be full.
func (c *Canvas) blurShape(s *shape, box image.Rectangle, weights []float32) (v target, full image.Rectangle, ok bool) {
	cover := target{box: s.box}
	defer c.release(&cover)
	c.draw(&cover, s, brush{word: 0xffffffff}, device.Paint, device.Over)
	if c.pass = nil; c.err != nil {
		return v, full, false
	}
	// The largest of the rectangles that the shape fills, less what the
	// blur takes in from around it.
	r := len(weights) / 2
	for _, q := range c.build.solid {
		if x := q.image(image.Point{}).Inset(r + 1); x.Dx()*x.Dy() > full.Dx()*full.Dy() {
			full = x
		}
	}
	rows := image.Rect(box.Min.X, max(box.Min.Y-r, s.box.Min.Y), box.Max.X, min(box.Max.Y+r, s.box.Max.Y))
	h, ok := c.gather(some(rows, box.Min), sourceOf(cover), 1, weights, image.Pt(1, 0), image.Point{})
	if !ok {
		return v, full, false
	}
	defer c.release(&h)
	v, ok = c.gather(box, sourceOf(h), 1, weights, image.Pt(0, 1), image.Point{})
	return v, full, ok
}

// paintShadow paints the pixels out of a shadow whose blurred blocks held,
// of f x f pixels, are in t. out and the blocks are counted from the
// canvas's pixel anchor. The pixels in full are covered all and get the
// colour alone.
func (c *Canvas) paintShadow(t device.Texture, held image.Rectangle, f int, anchor image.Point, full, out image.Rectangle, col gfx.Color) {
	scaled := func(to *target, _ image.Rectangle) (brush, bool) {
		w := append(c.words[:0], device.At(to.box.Min.X, to.box.Min.Y), uint32(f))
		w = appendPoint(w, anchor, held.Min, held.Max)
		c.words = append(w, premultiplied(col))
		return brush{flags: device.Blurred, word: uint32(device.Add(&c.f.Paints, c.words...)), image: t}, true
	}
	s := &c.shape
	put := func(r image.Rectangle, b func(*target, image.Rectangle) (brush, bool)) {
		if !r.Empty() {
			s.setRect(r.Add(anchor))
			c.compose(s, b)
		}
	}
	// The middle is one rectangle apart, unless compose would make a layer
	// of each part.
	full = full.Intersect(out)
	_, blended := c.blends(c.st.mode)
	apart := c.st.mode == gfx.SrcOver || blended && !unbounded(c.st.mode) && c.st.path == nil
	if !apart || full.Dx()*full.Dy() < 4096 {
		put(out, scaled)
		return
	}
	put(image.Rect(out.Min.X, out.Min.Y, out.Max.X, full.Min.Y), scaled)
	put(image.Rect(out.Min.X, full.Min.Y, full.Min.X, full.Max.Y), scaled)
	put(image.Rect(full.Max.X, full.Min.Y, out.Max.X, full.Max.Y), scaled)
	put(image.Rect(out.Min.X, full.Max.Y, out.Max.X, out.Max.Y), scaled)
	put(full, func(to *target, box image.Rectangle) (brush, bool) { return c.brushFor(col, to, box) })
}
