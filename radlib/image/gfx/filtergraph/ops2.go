package filtergraph

import (
	"image"
	"math"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// Caps on primitive parameters, so that a hostile graph cannot ask for
// unbounded work per pixel.
const (
	MaxConvolveOrder     = 32 // per axis
	MaxTurbulenceOctaves = 24
)

// Morphology erodes (the minimum) or dilates (the maximum) its input
// over a rectangle of RadiusX by RadiusY user units each side of each
// pixel. A zero or negative radius passes the input through, as Filter
// Effects 1 says.
type Morphology struct {
	Dilate           bool
	RadiusX, RadiusY float64
}

// Turbulence makes Perlin noise, as the reference code of Filter
// Effects 1 does: BaseFreqX and BaseFreqY in cycles per user unit,
// Octaves (capped at MaxTurbulenceOctaves), Seed (rounded), Stitch for
// stitchTiles="stitch" and Fractal for type="fractalNoise". The values
// are taken in the node's colour space.
type Turbulence struct {
	BaseFreqX, BaseFreqY float64
	Octaves              int
	Seed                 float64
	Stitch, Fractal      bool
}

// A Channel is a colour channel of DisplacementMap.
type Channel uint8

// The channels. The zero value is alpha, the spec's default.
const (
	ChannelA Channel = iota
	ChannelR
	ChannelG
	ChannelB
)

// DisplacementMap moves the pixels of In by the values of In2: a pixel
// takes the In pixel Scale*(C-0.5) user units away along each axis,
// where C is In2's XChannel or YChannel (non-premultiplied, 0 to 1).
// Only In2 is converted to the node's colour space; the result keeps
// In's.
type DisplacementMap struct {
	Scale              float64
	XChannel, YChannel Channel
}

// ConvolveMatrix applies a convolution kernel of OrderX by OrderY
// device pixels (kernelUnitLength is ignored, as in Chrome), row by
// row. Divisor 0 means the kernel's sum (or 1 if that is 0); TargetX
// and TargetY place the kernel. With PreserveAlpha the kernel applies
// to non-premultiplied colour and alpha is kept. A kernel whose length
// is not OrderX*OrderY, an order outside 1 to MaxConvolveOrder or a
// target outside the kernel passes the input through, as Filter
// Effects 1 says and Chrome does.
type ConvolveMatrix struct {
	OrderX, OrderY   int
	Kernel           []float64
	Divisor, Bias    float64
	TargetX, TargetY int
	Edge             EdgeMode
	PreserveAlpha    bool
}

// DiffuseLighting lights the input's alpha channel taken as a height
// map with the Lambertian model. The result is opaque. SurfaceScale and
// the light positions are in user units, so the lighting is the same
// however large the picture is drawn. The slope is measured over one
// pixel (kernelUnitLength is not supported).
type DiffuseLighting struct {
	SurfaceScale, Diffuse float64
	Color                 gfx.Color
	Light                 Light
}

// SpecularLighting lights the input's alpha channel taken as a height
// map with the Phong model. Exponent is not clamped to the spec's 1 to
// 128, as in resvg.
type SpecularLighting struct {
	SurfaceScale, Specular, Exponent float64
	Color                            gfx.Color
	Light                            Light
}

// A Light is a DistantLight, PointLight or SpotLight. Positions are in
// user units, angles in degrees.
type Light interface{ isLight() }

// DistantLight is a light infinitely far away in the direction given by
// Azimuth and Elevation.
type DistantLight struct{ Azimuth, Elevation float64 }

// PointLight is a light at a point.
type PointLight struct{ X, Y, Z float64 }

// SpotLight is a light at (X, Y, Z) pointing at (AtX, AtY, AtZ), its
// intensity falling off as the cosine of the angle from that direction
// to the power Exponent, cut off at Cone degrees (NaN for no cone).
type SpotLight struct {
	X, Y, Z, AtX, AtY, AtZ, Exponent, Cone float64
}

func (DistantLight) isLight() {}
func (PointLight) isLight()   {}
func (SpotLight) isLight()    {}

func (Morphology) arity() int { return 1 }

func (op Morphology) eval(c *evalCtx, n *nodeCtx) (*buffer, error) {
	rx, ry := op.RadiusX*c.sx, op.RadiusY*c.sy
	return c.unary(n, 80, func(in, out *buffer) {
		copy(out.pix, in.pix)
		if !(rx > 0 && ry > 0) {
			return
		}
		ix, iy := morphRadius(rx, c.w), morphRadius(ry, c.h)
		// Dilation runs over the whole region, so that input pixels
		// outside the node's subregion reach into it (the result is
		// clipped afterwards); erosion stops at the input's edges
		// rather than eating in from the transparent pixels past them.
		area := image.Rect(0, 0, c.w, c.h)
		if !op.Dilate {
			area = in.sub
		}
		morph(out.pix, c.w, c.h, ix, iy, op.Dilate, area)
	})
}

// morphRadius rounds a radius in pixels, clipping it to the size.
func morphRadius(r float64, size int) int {
	if r <= 0 {
		return 0
	}
	return int(math.Min(math.Max(math.Round(r), 1), float64(size)))
}

// morph runs a min or max filter over sub in place, rows then columns;
// windows stop at sub's edges.
func morph(pix []byte, w, h, rx, ry int, dilate bool, sub image.Rectangle) {
	if sub.Empty() {
		return
	}
	n := max(sub.Dx(), sub.Dy())
	line := make([]uint8, n)
	res := make([]uint8, n)
	dq := make([]int, n)
	run := func(r, cnt int, at func(i int) int) {
		for ch := 0; ch < 4; ch++ {
			for i := 0; i < cnt; i++ {
				line[i] = pix[at(i)+ch]
			}
			slideExtreme(line[:cnt], res[:cnt], dq, r, dilate)
			for i := 0; i < cnt; i++ {
				pix[at(i)+ch] = res[i]
			}
		}
	}
	if rx > 0 {
		for y := sub.Min.Y; y < sub.Max.Y; y++ {
			run(rx, sub.Dx(), func(i int) int { return (y*w + sub.Min.X + i) * 4 })
		}
	}
	if ry > 0 {
		for x := sub.Min.X; x < sub.Max.X; x++ {
			run(ry, sub.Dy(), func(i int) int { return ((sub.Min.Y+i)*w + x) * 4 })
		}
	}
}

// slideExtreme sets res[i] to the minimum (or maximum) of
// in[i-r .. i+r] with a monotonic queue, in O(len(in)).
func slideExtreme(in, res []uint8, dq []int, r int, max bool) {
	n := len(in)
	head, tail := 0, 0
	better := func(a, b uint8) bool {
		if max {
			return a >= b
		}
		return a <= b
	}
	next := 0
	for i := 0; i < n; i++ {
		for ; next < n && next <= i+r; next++ {
			for tail > head && better(in[next], in[dq[tail-1]]) {
				tail--
			}
			dq[tail] = next
			tail++
		}
		for dq[head] < i-r {
			head++
		}
		res[i] = in[dq[head]]
	}
}

func (DisplacementMap) arity() int { return 2 }

func (op DisplacementMap) eval(c *evalCtx, n *nodeCtx) (*buffer, error) {
	if err := c.charge(20); err != nil {
		return nil, err
	}
	img := n.in[0]
	m, err := n.input(c, 1)
	if err != nil {
		return nil, err
	}
	out, err := c.alloc(img.linear)
	if err != nil {
		return nil, err
	}
	sx, sy := op.Scale*c.xf.A, op.Scale*c.xf.D
	if math.IsNaN(sx) || math.IsInf(sx, 0) || math.IsNaN(sy) || math.IsInf(sy, 0) {
		sx, sy = 0, 0
	}
	// Byte offsets of the channels in B, G, R, A order.
	chOff := [...]int{ChannelA: 3, ChannelR: 2, ChannelG: 1, ChannelB: 0}
	xo, yo := chOff[op.XChannel%4], chOff[op.YChannel%4]
	for y := n.sub.Min.Y; y < n.sub.Max.Y; y++ {
		for x := n.sub.Min.X; x < n.sub.Max.X; x++ {
			i := (y*c.w + x) * 4
			a := m.pix[i+3]
			cx, cy := m.pix[i+xo], m.pix[i+yo]
			if xo != 3 {
				cx = unpremul(cx, a)
			}
			if yo != 3 {
				cy = unpremul(cy, a)
			}
			fx := math.Floor(float64(x) + sx*(float64(cx)/255-0.5))
			fy := math.Floor(float64(y) + sy*(float64(cy)/255-0.5))
			if !(fx >= 0 && fy >= 0 && fx < float64(c.w) && fy < float64(c.h)) {
				continue
			}
			px, py := int(fx), int(fy)
			copy(out.pix[i:i+4], img.pix[(py*c.w+px)*4:])
		}
	}
	n.release(c, m)
	return out, nil
}

func (ConvolveMatrix) arity() int { return 1 }

func (op ConvolveMatrix) valid() bool {
	if op.OrderX < 1 || op.OrderY < 1 || op.OrderX > MaxConvolveOrder || op.OrderY > MaxConvolveOrder {
		return false
	}
	if len(op.Kernel) != op.OrderX*op.OrderY || op.TargetX < 0 || op.TargetX >= op.OrderX || op.TargetY < 0 || op.TargetY >= op.OrderY {
		return false
	}
	for _, v := range append([]float64{op.Divisor, op.Bias}, op.Kernel...) {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

func (op ConvolveMatrix) eval(c *evalCtx, n *nodeCtx) (*buffer, error) {
	if !op.valid() {
		return c.unary(n, 1, func(in, out *buffer) { copy(out.pix, in.pix) })
	}
	if op.PreserveAlpha {
		done, err := c.scratch(c.pixels()) // the non-premultiplied copy
		if err != nil {
			return nil, err
		}
		defer done()
	}
	return c.unary(n, float64(op.OrderX*op.OrderY*5+16), func(in, out *buffer) {
		div := op.Divisor
		if div == 0 {
			for _, k := range op.Kernel {
				div += k
			}
			if math.Abs(div) < 1e-6 {
				div = 1 // a kernel summing to zero, up to rounding
			}
		}
		src := in.pix
		if op.PreserveAlpha {
			// Work on non-premultiplied colour.
			src = make([]byte, len(in.pix))
			for i := 0; i+3 < len(src); i += 4 {
				a := in.pix[i+3]
				src[i], src[i+1], src[i+2], src[i+3] = unpremul(in.pix[i], a), unpremul(in.pix[i+1], a), unpremul(in.pix[i+2], a), a
			}
		}
		ox, oy := op.OrderX, op.OrderY
		// Edge modes extend the input's subregion; outside it the input
		// is transparent.
		is := in.sub
		for y := n.sub.Min.Y; y < n.sub.Max.Y; y++ {
			for x := n.sub.Min.X; x < n.sub.Max.X; x++ {
				var sum [4]float64
				for i := 0; i < oy && !is.Empty(); i++ {
					sy := edgeIndex(y-op.TargetY+i-is.Min.Y, is.Dy(), op.Edge)
					if sy < 0 {
						continue
					}
					sy += is.Min.Y
					for j := 0; j < ox; j++ {
						sxx := edgeIndex(x-op.TargetX+j-is.Min.X, is.Dx(), op.Edge)
						if sxx < 0 {
							continue
						}
						sxx += is.Min.X
						k := op.Kernel[(oy-i-1)*ox+(ox-j-1)]
						p := src[(sy*c.w+sxx)*4:]
						sum[0] += float64(p[0]) * k
						sum[1] += float64(p[1]) * k
						sum[2] += float64(p[2]) * k
						sum[3] += float64(p[3]) * k
					}
				}
				o := out.pix[(y*c.w+x)*4 : (y*c.w+x)*4+4]
				if op.PreserveAlpha {
					a := in.pix[(y*c.w+x)*4+3]
					for k := 0; k < 3; k++ {
						v := clamp255(sum[k]/div + op.Bias*255)
						o[k] = premul(v, a)
					}
					o[3] = a
					continue
				}
				a := clamp255(sum[3]/div + op.Bias*255)
				o[3] = a
				for k := 0; k < 3; k++ {
					o[k] = min(clamp255(sum[k]/div+op.Bias*float64(a)), a)
				}
			}
		}
	})
}

func clamp255(v float64) uint8 {
	if !(v > 0) {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}
