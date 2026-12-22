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

// blurCost charges a blur's work and counts its scratch copy as live:
// the region grown by the blur's reach, or for EdgeDuplicate and
// EdgeWrap the input's subregion grown by it. The returned function
// releases it.
func (c *evalCtx) blurCost(sx, sy float64, edge EdgeMode, sub image.Rectangle) (func(), error) {
	px, _ := blur.New(sx)
	py, _ := blur.New(sy)
	if edge == EdgeNone || sub.Empty() {
		sub = image.Rect(0, 0, c.w, c.h)
	}
	area := float64(sub.Dx()+2*px.Pad) * float64(sub.Dy()+2*py.Pad)
	if area*4 > math.MaxInt32 {
		return nil, fmt.Errorf("%w: blur", ErrTooLarge)
	}
	extra := area
	// Three box passes per direction over four channels, plus copies.
	if err := c.chargeN(area, 30); err != nil {
		return nil, err
	}
	return c.scratch(int64(extra))
}

// blurBuffer blurs a w×h region buffer in place; for EdgeDuplicate and
// EdgeWrap, the input within sub is extended past its edges first.
func blurBuffer(pix []byte, w, h int, sx, sy float64, edge EdgeMode, sub image.Rectangle) {
	var px, py *blur.Plan
	padX, padY := 0, 0
	if p, ok := blur.New(sx); ok {
		px, padX = &p, p.Pad
	}
	if p, ok := blur.New(sy); ok {
		py, padY = &p, p.Pad
	}
	if sub.Empty() {
		return
	}
	if edge == EdgeNone {
		// The three box passes must spread into transparent margins
		// around the region, or what crosses an edge in one pass would
		// be lost to the next.
		ew, eh := w+2*padX, h+2*padY
		ext := make([]byte, ew*eh*4)
		for y := 0; y < h; y++ {
			copy(ext[((y+padY)*ew+padX)*4:], pix[y*w*4:(y+1)*w*4])
		}
		blur.PlaneXY(px, py, ext, ew, eh, ew*4)
		for y := 0; y < h; y++ {
			copy(pix[y*w*4:(y+1)*w*4], ext[((y+padY)*ew+padX)*4:])
		}
		return
	}
	// Extend the subregion by the blur's reach with edge pixels, blur
	// that, and copy the centre back.
	sw, sh := sub.Dx(), sub.Dy()
	ew, eh := sw+2*padX, sh+2*padY
	ext := make([]byte, ew*eh*4)
	for y := 0; y < eh; y++ {
		syy := edgeIndex(y-padY, sh, edge)
		for x := 0; x < ew; x++ {
			sxx := edgeIndex(x-padX, sw, edge)
			if sxx < 0 || syy < 0 {
				continue
			}
			copy(ext[(y*ew+x)*4:(y*ew+x)*4+4], pix[((sub.Min.Y+syy)*w+sub.Min.X+sxx)*4:])
		}
	}
	blur.PlaneXY(px, py, ext, ew, eh, ew*4)
	clear(pix)
	for y := 0; y < sh; y++ {
		copy(pix[((sub.Min.Y+y)*w+sub.Min.X)*4:((sub.Min.Y+y)*w+sub.Max.X)*4], ext[((y+padY)*ew+padX)*4:])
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
	if err := c.charge(4); err != nil {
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
	if err := c.charge(float64(len(n.in)) + 1); err != nil {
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
	if err := c.charge(16); err != nil {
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
	return c.unary(n, 4, func(in, out *buffer) {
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
	// Tables in B, G, R, A order.
	luts := [4][256]uint8{op.B.lut(), op.G.lut(), op.R.lut(), op.A.lut()}
	return c.unary(n, 2, func(in, out *buffer) {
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
	return c.unary(n, 4, func(in, out *buffer) {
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
	if err := c.charge(4); err != nil {
		return nil, err
	}
	out, err := c.alloc(false)
	if err != nil {
		return nil, err
	}
	if op.Draw != nil {
		s := gfx.NewSurfaceFrom(out.pix, c.w, c.h, c.w*4)
		s.SetTransform(c.xf)
		op.Draw(s)
	}
	toSpace(out, n.node.LinearRGB)
	return out, nil
}

func (Tile) arity() int { return 1 }

func (Tile) eval(c *evalCtx, n *nodeCtx) (*buffer, error) {
	return c.unary(n, 1, func(in, out *buffer) {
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
