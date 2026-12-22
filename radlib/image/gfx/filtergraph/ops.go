package filtergraph

import (
	"fmt"
	"image"
	"math"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/image/gfx/internal/blur"
)

// clone returns a live copy of b in its own colour space.
func (c *evalCtx) clone(b *buffer) (*buffer, error) {
	out, err := c.alloc(b.linear)
	if err != nil {
		return nil, err
	}
	copy(out.pix, b.pix)
	out.sub = b.sub
	return out, nil
}

// unary runs fn from the node's first input (converted) into a new
// buffer in the node's colour space.
func (c *evalCtx) unary(n *nodeCtx, perPixel float64, fn func(in, out *buffer)) (*buffer, error) {
	if err := c.charge(perPixel); err != nil {
		return nil, err
	}
	in, err := n.input(c, 0)
	if err != nil {
		return nil, err
	}
	out, err := c.alloc(n.node.LinearRGB)
	if err != nil {
		return nil, err
	}
	fn(in, out)
	n.release(c, in)
	return out, nil
}

func (GaussianBlur) arity() int { return 1 }

func (op GaussianBlur) eval(c *evalCtx, n *nodeCtx) (*buffer, error) {
	sx, sy := op.StdDevX*c.sx, op.StdDevY*c.sy
	done, err := c.blurCost(sx, sy, op.Edge, n.in[0].sub)
	if err != nil {
		return nil, err
	}
	defer done()
	return c.unary(n, 1, func(in, out *buffer) {
		copy(out.pix, in.pix)
		if !(sx >= 0 && sy >= 0) || (sx == 0 && sy == 0) {
			return // negative, NaN or zero: the input passes through
		}
		blurBuffer(out.pix, c.w, c.h, sx, sy, op.Edge, in.sub)
	})
}

// Standard deviations past shrinkSigma pixels blur a copy shrunk so that
// they come to about shrunkSigma: the result is as smooth, it costs less,
// and no standard deviation is too large.
const (
	shrinkSigma = 48
	shrunkSigma = 24
)

// A blurPlan is how blurBuffer blurs one buffer: the area it works on,
// the size of the copy it blurs (the area's own, unless shrunk) and the
// standard deviations and plans at that size.
type blurPlan struct {
	area   image.Rectangle
	nx, ny int
	px, py *blur.Plan
	// clear is set when the blur spreads the area so thin that nothing
	// is left.
	clear bool
}

// planBlur plans a blur of a w by h region by (sx, sy) pixels, whose
// input covers sub. The edge modes other than EdgeNone extend that
// subregion.
func planBlur(w, h int, sx, sy float64, edge EdgeMode, sub image.Rectangle) blurPlan {
	p := blurPlan{area: sub}
	if edge == EdgeNone || sub.Empty() {
		p.area = image.Rect(0, 0, w, h)
	}
	axis := func(size int, s float64) (int, *blur.Plan) {
		n := size
		if s > shrinkSigma {
			if edge == EdgeNone && s > 512*float64(size) {
				p.clear = true
			}
			n = max(1, int(float64(size)*shrunkSigma/s))
			// One cell is the least there is: the rest of a huge
			// deviation makes no difference to it.
			s = min(s*float64(n)/float64(size), shrinkSigma)
		}
		if pl, ok := blur.New(s); ok {
			return n, &pl
		}
		return n, nil
	}
	p.nx, p.px = axis(p.area.Dx(), sx)
	p.ny, p.py = axis(p.area.Dy(), sy)
	return p
}

// pads returns how far the blur spreads, in pixels of the blurred copy.
func (p *blurPlan) pads() (x, y int) {
	if p.px != nil {
		x = p.px.Pad
	}
	if p.py != nil {
		y = p.py.Pad
	}
	return x, y
}

// blurCost charges a blur's work and counts its scratch copies as live:
// the area it works on, shrunk for a large blur, and grown by the blur's
// reach. The returned function releases them.
func (c *evalCtx) blurCost(sx, sy float64, edge EdgeMode, sub image.Rectangle) (func(), error) {
	if !(sx >= 0 && sy >= 0) || (sx == 0 && sy == 0) {
		return func() {}, nil // the input passes through
	}
	p := planBlur(c.w, c.h, sx, sy, edge, sub)
	if p.clear {
		return func() {}, nil
	}
	padX, padY := p.pads()
	area := float64(p.nx+2*padX) * float64(p.ny+2*padY)
	if area*4 > math.MaxInt32 {
		return nil, fmt.Errorf("%w: blur", ErrTooLarge)
	}
	per := 0.0
	for _, pl := range [...]*blur.Plan{p.px, p.py} {
		switch {
		case pl == nil:
		case pl.Kernel != nil:
			per += costBlurKernel + costBlurTap*float64(len(pl.Kernel))
		default:
			per += costBlurBox
		}
	}
	if err := c.chargeN(area, per); err != nil {
		return nil, err
	}
	scratch := int64(area)
	if p.nx != p.area.Dx() || p.ny != p.area.Dy() {
		if err := c.charge(costResample); err != nil {
			return nil, err
		}
		scratch += int64(p.nx) * int64(p.ny)
	}
	return c.scratch(scratch)
}

// The costs of blurring one pixel in one direction, with a kernel or
// with three boxes, and of shrinking and growing one.
const (
	costBlurKernel = 10
	costBlurTap    = 3
	costBlurBox    = 30
	costResample   = 18
)

// blurBuffer blurs a w×h region buffer in place; for EdgeDuplicate and
// EdgeWrap, the input within sub is extended past its edges first.
func blurBuffer(pix []byte, w, h int, sx, sy float64, edge EdgeMode, sub image.Rectangle) {
	if sub.Empty() {
		return
	}
	p := planBlur(w, h, sx, sy, edge, sub)
	if p.clear {
		clear(pix)
		return
	}
	a := p.area
	if p.nx == a.Dx() && p.ny == a.Dy() {
		ext, ew := p.blur(pix, w, a, edge)
		if edge != EdgeNone {
			clear(pix)
		}
		padX, padY := p.pads()
		for y := 0; y < a.Dy(); y++ {
			copy(pix[((a.Min.Y+y)*w+a.Min.X)*4:((a.Min.Y+y)*w+a.Max.X)*4], ext[((y+padY)*ew+padX)*4:])
		}
		return
	}
	small := make([]byte, p.nx*p.ny*4)
	shrink(small, p.nx, p.ny, pix, w, a)
	ext, ew := p.blur(small, p.nx, image.Rect(0, 0, p.nx, p.ny), edge)
	if edge != EdgeNone {
		clear(pix)
	}
	p.grow(pix, w, ext, ew)
}

// blur returns the pixels of a, in a buffer w pixels wide, blurred in a
// new buffer that has the blur's reach around them, and its width. The
// margins matter without an edge mode too: what crosses an edge in one
// of the three box passes would be lost to the next.
func (p *blurPlan) blur(pix []byte, w int, a image.Rectangle, edge EdgeMode) ([]byte, int) {
	padX, padY := p.pads()
	sw, sh := a.Dx(), a.Dy()
	ew, eh := sw+2*padX, sh+2*padY
	ext := make([]byte, ew*eh*4)
	if edge == EdgeNone {
		for y := 0; y < sh; y++ {
			copy(ext[((y+padY)*ew+padX)*4:], pix[((a.Min.Y+y)*w+a.Min.X)*4:((a.Min.Y+y)*w+a.Max.X)*4])
		}
	} else {
		for y := 0; y < eh; y++ {
			syy := edgeIndex(y-padY, sh, edge)
			for x := 0; x < ew; x++ {
				sxx := edgeIndex(x-padX, sw, edge)
				copy(ext[(y*ew+x)*4:(y*ew+x)*4+4], pix[((a.Min.Y+syy)*w+a.Min.X+sxx)*4:])
			}
		}
	}
	blur.PlaneXY(p.px, p.py, ext, ew, eh, ew*4)
	return ext, ew
}

// shrink averages the pixels of a, in a buffer w pixels wide, into nx by
// ny cells that divide it evenly. Pixels on the border of two cells count
// to each by the part inside it.
func shrink(dst []byte, nx, ny int, pix []byte, w int, a image.Rectangle) {
	// For each column (and row), its cell and its share of it; the rest
	// belongs to the next cell.
	split := func(size, n int) ([]int32, []float32) {
		cell, share := make([]int32, size), make([]float32, size)
		for i := range cell {
			k := i * n / size
			// The cell ends at (k+1)*size/n.
			cell[i] = int32(k)
			share[i] = float32(min(1, float64(k+1)*float64(size)/float64(n)-float64(i)))
		}
		return cell, share
	}
	cx, wx := split(a.Dx(), nx)
	cy, wy := split(a.Dy(), ny)
	inv := float32(float64(nx) * float64(ny) / (float64(a.Dx()) * float64(a.Dy())))
	// line has one cell more than a row, for the last column's empty
	// share of the next cell; sum holds this row of cells, next the one
	// after it.
	line := make([]float32, (nx+1)*4)
	sum, next := make([]float32, nx*4), make([]float32, nx*4)
	for y := 0; y < a.Dy(); y++ {
		clear(line)
		row := pix[((a.Min.Y+y)*w+a.Min.X)*4 : ((a.Min.Y+y)*w+a.Max.X)*4]
		for x, k := range cx {
			p := row[x*4 : x*4+4 : x*4+4]
			if p[3] == 0 {
				continue
			}
			l := line[k*4 : k*4+8 : k*4+8]
			t := wx[x]
			for ch := 0; ch < 4; ch++ {
				v := float32(p[ch])
				l[ch] += v * t
				l[ch+4] += v * (1 - t)
			}
		}
		t := wy[y]
		for i := range sum {
			sum[i] += line[i] * t
			next[i] += line[i] * (1 - t)
		}
		if y+1 == a.Dy() || cy[y+1] != cy[y] {
			out := dst[int(cy[y])*nx*4:]
			for i, v := range sum {
				out[i] = uint8(min(255, v*inv+0.5))
			}
			sum, next = next, sum
			clear(next)
		}
	}
}

// grow draws the blurred copy ext, ew pixels wide with the blur's reach
// around it, back over the area, interpolating between its pixels.
func (p *blurPlan) grow(pix []byte, w int, ext []byte, ew int) {
	a := p.area
	padX, padY := p.pads()
	eh := len(ext) / 4 / ew
	// at returns the pixels of ext on either side of pixel i's centre
	// and how far it is from the first to the second.
	at := func(i, size, n, pad, lim int) (int, int, float32) {
		u := (float64(i)+0.5)*float64(n)/float64(size) - 0.5
		k := math.Floor(u)
		c := func(v int) int { return min(max(v, 0), lim-1) }
		return c(int(k) + pad), c(int(k) + pad + 1), float32(u - k)
	}
	line := make([]float32, ew*4)
	x0, x1, tx := make([]int, a.Dx()), make([]int, a.Dx()), make([]float32, a.Dx())
	for x := range x0 {
		x0[x], x1[x], tx[x] = at(x, a.Dx(), p.nx, padX, ew)
	}
	for y := 0; y < a.Dy(); y++ {
		y0, y1, t := at(y, a.Dy(), p.ny, padY, eh)
		r0, r1 := ext[y0*ew*4:(y0+1)*ew*4], ext[y1*ew*4:(y1+1)*ew*4]
		for i := range line {
			v := float32(r0[i])
			line[i] = v + (float32(r1[i])-v)*t
		}
		out := pix[((a.Min.Y+y)*w+a.Min.X)*4 : ((a.Min.Y+y)*w+a.Max.X)*4]
		for x, t := range tx {
			p, q := line[x0[x]*4:x0[x]*4+4], line[x1[x]*4:x1[x]*4+4]
			o := out[x*4 : x*4+4 : x*4+4]
			for ch := 0; ch < 4; ch++ {
				o[ch] = uint8(min(255, p[ch]+(q[ch]-p[ch])*t+0.5))
			}
			o[0], o[1], o[2] = min(o[0], o[3]), min(o[1], o[3]), min(o[2], o[3])
		}
	}
}

// edgeIndex maps an index past [0, n) by the edge mode; -1 means
// transparent.
func edgeIndex(i, n int, edge EdgeMode) int {
	if i >= 0 && i < n {
		return i
	}
	switch edge {
	case EdgeDuplicate:
		return min(max(i, 0), n-1)
	case EdgeWrap:
		return ((i % n) + n) % n
	}
	return -1
}

func (Offset) arity() int { return 1 }

func (op Offset) eval(c *evalCtx, n *nodeCtx) (*buffer, error) {
	dx, dy := op.DX*c.xf.A, op.DY*c.xf.D
	return c.unary(n, 1, func(in, out *buffer) {
		shift(out.pix, in.pix, c.w, c.h, dx, dy)
	})
}

// shift copies src into dst moved by (dx, dy) pixels, rounded.
func shift(dst, src []byte, w, h int, dx, dy float64) {
	if math.IsNaN(dx) || math.IsNaN(dy) || math.Abs(dx) >= float64(w) || math.Abs(dy) >= float64(h) {
		return
	}
	ox, oy := int(math.Round(dx)), int(math.Round(dy))
	for y := max(0, oy); y < min(h, h+oy); y++ {
		sy := y - oy
		x0, x1 := max(0, ox), min(w, w+ox)
		if x0 >= x1 {
			return
		}
		copy(dst[(y*w+x0)*4:(y*w+x1)*4], src[(sy*w+x0-ox)*4:])
	}
}

func (Flood) arity() int { return 0 }

func (op Flood) eval(c *evalCtx, n *nodeCtx) (*buffer, error) {
	if err := c.charge(1); err != nil {
		return nil, err
	}
	out, err := c.alloc(n.node.LinearRGB)
	if err != nil {
		return nil, err
	}
	fill(out.pix, c.w, n.sub, premulColor(colorIn(op.Color, n.node.LinearRGB)))
	return out, nil
}

// fill sets the pixels of r to p.
func fill(pix []byte, w int, r image.Rectangle, p [4]uint8) {
	if p == [4]uint8{} {
		return
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := pix[(y*w+r.Min.X)*4 : (y*w+r.Max.X)*4]
		for i := 0; i < len(row); i += 4 {
			copy(row[i:i+4], p[:])
		}
	}
}

func (Composite) arity() int { return 2 }

func (op Composite) eval(c *evalCtx, n *nodeCtx) (*buffer, error) {
	cost := 10.0
	if op.Operator == CompositeArithmetic {
		cost = 50
	}
	if err := c.charge(cost); err != nil {
		return nil, err
	}
	a, err := n.input(c, 0)
	if err != nil {
		return nil, err
	}
	b, err := n.input(c, 1)
	if err != nil {
		return nil, err
	}
	out, err := c.alloc(n.node.LinearRGB)
	if err != nil {
		return nil, err
	}
	composite(out.pix, a.pix, b.pix, op)
	n.release(c, a)
	n.release(c, b)
	return out, nil
}

// composite writes s op d (premultiplied) into out.
func composite(out, s, d []byte, op Composite) {
	if op.Operator == CompositeArithmetic {
		k1, k2, k3, k4 := op.K1, op.K2, op.K3, op.K4
		for _, k := range [...]*float64{&k1, &k2, &k3, &k4} {
			if math.IsNaN(*k) || math.IsInf(*k, 0) {
				*k = 0
			}
		}
		for i := 0; i+3 < len(out); i += 4 {
			var r [4]float64
			for k := 3; k >= 0; k-- {
				i1, i2 := float64(s[i+k])/255, float64(d[i+k])/255
				v := k1*i1*i2 + k2*i1 + k3*i2 + k4
				r[k] = math.Min(1, math.Max(0, v))
			}
			for k := 0; k < 3; k++ {
				r[k] = math.Min(r[k], r[3])
			}
			for k := 0; k < 4; k++ {
				out[i+k] = uint8(r[k]*255 + 0.5)
			}
		}
		return
	}
	for i := 0; i+3 < len(out); i += 4 {
		sa, da := uint32(s[i+3]), uint32(d[i+3])
		for k := 0; k < 4; k++ {
			sc, dc := uint32(s[i+k]), uint32(d[i+k])
			var v uint32
			switch op.Operator {
			case CompositeOver:
				v = sc*255 + dc*(255-sa)
			case CompositeIn:
				v = sc * da
			case CompositeOut:
				v = sc * (255 - da)
			case CompositeAtop:
				v = sc*da + dc*(255-sa)
			case CompositeXor:
				v = sc*(255-da) + dc*(255-sa)
			case CompositeLighter:
				v = min(255*255, (sc+dc)*255)
			}
			out[i+k] = uint8((v + 127) / 255)
		}
	}
}

func (Merge) arity() int { return -1 }

func (op Merge) eval(c *evalCtx, n *nodeCtx) (*buffer, error) {
	if err := c.charge(5 * float64(len(n.in))); err != nil {
		return nil, err
	}
	out, err := c.alloc(n.node.LinearRGB)
	if err != nil {
		return nil, err
	}
	for k := range n.in {
		in, err := n.input(c, k)
		if err != nil {
			return nil, err
		}
		over(out.pix, in.pix)
		n.release(c, in)
	}
	return out, nil
}

// over draws src over dst in place.
func over(dst, src []byte) {
	for i := 0; i+3 < len(dst); i += 4 {
		sa := uint32(src[i+3])
		if sa == 0 {
			continue
		}
		if sa == 255 {
			copy(dst[i:i+4], src[i:i+4])
			continue
		}
		for k := 0; k < 4; k++ {
			dst[i+k] = uint8((uint32(src[i+k])*255 + uint32(dst[i+k])*(255-sa) + 127) / 255)
		}
	}
}

func (Blend) arity() int { return 2 }

func (op Blend) eval(c *evalCtx, n *nodeCtx) (*buffer, error) {
	cost := 6.0
	if op.Mode != gfx.SrcOver {
		cost = 120
	}
	if err := c.charge(cost); err != nil {
		return nil, err
	}
	a, err := n.input(c, 0)
	if err != nil {
		return nil, err
	}
	b, err := n.input(c, 1)
	if err != nil {
		return nil, err
	}
	out, err := c.alloc(n.node.LinearRGB)
	if err != nil {
		return nil, err
	}
	copy(out.pix, b.pix)
	if op.Mode == gfx.SrcOver {
		over(out.pix, a.pix)
	} else {
		dst := gfx.NewSurfaceFrom(out.pix, c.w, c.h, c.w*4)
		dst.SetBlendMode(op.Mode)
		dst.DrawImage(gfx.NewSurfaceFrom(a.pix, c.w, c.h, c.w*4), gfx.Rect{W: float64(c.w), H: float64(c.h)})
	}
	n.release(c, a)
	n.release(c, b)
	return out, nil
}

func (ColorMatrix) arity() int { return 1 }

func (op ColorMatrix) eval(c *evalCtx, n *nodeCtx) (*buffer, error) {
	m := op.Matrix
	for i, v := range m {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			m[i] = 0
		}
	}
	return c.unary(n, 50, func(in, out *buffer) {
		zero := matrixPixel(&m, 0, 0, 0, 0)
		for i := 0; i+3 < len(out.pix); i += 4 {
			a := in.pix[i+3]
			if a == 0 {
				copy(out.pix[i:i+4], zero[:])
				continue
			}
			p := matrixPixel(&m, unpremul(in.pix[i+2], a), unpremul(in.pix[i+1], a), unpremul(in.pix[i], a), a)
			copy(out.pix[i:i+4], p[:])
		}
	})
}

// matrixPixel applies a colour matrix to one non-premultiplied pixel
// and returns it premultiplied as B, G, R, A.
func matrixPixel(m *[20]float64, r, g, b, a uint8) [4]uint8 {
	v := [4]float64{float64(r) / 255, float64(g) / 255, float64(b) / 255, float64(a) / 255}
	var o [4]float64
	for k := 0; k < 4; k++ {
		x := m[k*5]*v[0] + m[k*5+1]*v[1] + m[k*5+2]*v[2] + m[k*5+3]*v[3] + m[k*5+4]
		o[k] = math.Min(1, math.Max(0, x))
	}
	oa := uint8(o[3]*255 + 0.5)
	return [4]uint8{premul(uint8(o[2]*255+0.5), oa), premul(uint8(o[1]*255+0.5), oa), premul(uint8(o[0]*255+0.5), oa), oa}
}

func (ComponentTransfer) arity() int { return 1 }

func (op ComponentTransfer) eval(c *evalCtx, n *nodeCtx) (*buffer, error) {
	if err := c.chargeN(4*256, 60); err != nil { // the tables: a power each
		return nil, err
	}
	// Tables in B, G, R, A order.
	luts := [4][256]uint8{op.B.lut(), op.G.lut(), op.R.lut(), op.A.lut()}
	return c.unary(n, 10, func(in, out *buffer) {
		for i := 0; i+3 < len(out.pix); i += 4 {
			a := in.pix[i+3]
			na := luts[3][a]
			for k := 0; k < 3; k++ {
				out.pix[i+k] = premul(luts[k][unpremul(in.pix[i+k], a)], na)
			}
			out.pix[i+3] = na
		}
	})
}

// lut tabulates a transfer function over 8-bit values.
func (t Transfer) lut() [256]uint8 {
	var l [256]uint8
	for i := range l {
		v := t.apply(float64(i) / 255)
		if math.IsNaN(v) {
			v = 0
		}
		l[i] = uint8(math.Min(1, math.Max(0, v))*255 + 0.5)
	}
	return l
}

func (t Transfer) apply(c float64) float64 {
	switch t.Type {
	case Table:
		n := len(t.Table) - 1
		if n < 0 {
			return c
		}
		if n == 0 {
			return t.Table[0]
		}
		k := min(int(c*float64(n)), n-1)
		return t.Table[k] + (c-float64(k)/float64(n))*float64(n)*(t.Table[k+1]-t.Table[k])
	case Discrete:
		n := len(t.Table)
		if n == 0 {
			return c
		}
		return t.Table[min(int(c*float64(n)), n-1)]
	case Linear:
		return t.Slope*c + t.Intercept
	case Gamma:
		return t.Amplitude*math.Pow(c, t.Exponent) + t.Offset
	}
	return c
}

func (DropShadow) arity() int { return 1 }

func (op DropShadow) eval(c *evalCtx, n *nodeCtx) (*buffer, error) {
	sx, sy := op.StdDevX*c.sx, op.StdDevY*c.sy
	dx, dy := op.DX*c.xf.A, op.DY*c.xf.D
	col := premulColor(colorIn(op.Color, n.node.LinearRGB))
	done, err := c.blurCost(sx, sy, EdgeNone, n.in[0].sub)
	if err != nil {
		return nil, err
	}
	defer done()
	done2, err := c.scratch(c.pixels()) // the shadow buffer
	if err != nil {
		return nil, err
	}
	defer done2()
	return c.unary(n, 14, func(in, out *buffer) {
		// The shadow: the input's alpha, blurred, offset and coloured.
		sh := make([]byte, len(in.pix))
		for i := 3; i < len(sh); i += 4 {
			sh[i] = in.pix[i]
		}
		if sx >= 0 && sy >= 0 && (sx > 0 || sy > 0) {
			blurBuffer(sh, c.w, c.h, sx, sy, EdgeNone, in.sub)
		}
		shift(out.pix, sh, c.w, c.h, dx, dy)
		for i := 0; i+3 < len(out.pix); i += 4 {
			a := out.pix[i+3]
			for k := 0; k < 4; k++ {
				out.pix[i+k] = premul(col[k], a)
			}
		}
		over(out.pix, in.pix)
	})
}

func (Image) arity() int { return 0 }

func (op Image) eval(c *evalCtx, n *nodeCtx) (*buffer, error) {
	// Draw's own work is the caller's to bound.
	if err := c.charge(costConvert); err != nil {
		return nil, err
	}
	out, err := c.alloc(false)
	if err != nil {
		return nil, err
	}
	if op.Draw != nil {
		c.pool = nil // Draw may need the memory
		s := gfx.NewSurfaceFrom(out.pix, c.w, c.h, c.w*4)
		s.SetTransform(c.xf)
		op.Draw(s)
	}
	toSpace(out, n.node.LinearRGB)
	return out, nil
}

func (Tile) arity() int { return 1 }

func (Tile) eval(c *evalCtx, n *nodeCtx) (*buffer, error) {
	return c.unary(n, 8, func(in, out *buffer) {
		t := in.sub
		if t.Empty() {
			return
		}
		tw, th := t.Dx(), t.Dy()
		for y := n.sub.Min.Y; y < n.sub.Max.Y; y++ {
			ty := t.Min.Y + ((y-t.Min.Y)%th+th)%th
			for x := n.sub.Min.X; x < n.sub.Max.X; x++ {
				tx := t.Min.X + ((x-t.Min.X)%tw+tw)%tw
				copy(out.pix[(y*c.w+x)*4:(y*c.w+x)*4+4], in.pix[(ty*c.w+tx)*4:])
			}
		}
	})
}
