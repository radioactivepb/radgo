package jxl

import (
	"math"
	"sync"
)

type vec3 [3]float64
type mat3 [3]vec3

func (a mat3) mul(b mat3) (c mat3) {
	for i := range c {
		for j := range c[i] {
			c[i][j] = a[i][0]*b[0][j] + a[i][1]*b[1][j] + a[i][2]*b[2][j]
		}
	}
	return c
}

func (a mat3) apply(v vec3) (r vec3) {
	for i := range r {
		r[i] = a[i][0]*v[0] + a[i][1]*v[1] + a[i][2]*v[2]
	}
	return r
}

// inverse fails for a matrix without one.
func (a mat3) inverse() (b mat3) {
	det := 0.
	for i := range 3 {
		j, k := (i+1)%3, (i+2)%3
		for n := range 3 {
			m, l := (n+1)%3, (n+2)%3
			b[n][i] = a[j][m]*a[k][l] - a[j][l]*a[k][m]
		}
		det += a[0][i] * b[i][0]
	}
	if math.Abs(det) < 1e-10 {
		fail("primaries")
	}
	for i := range b {
		for j := range b[i] {
			b[i][j] /= det
		}
	}
	return b
}

// whitePoint and primariesOf give the numbers behind the names.
func (c *colorEncoding) whitePoint() xy {
	switch c.white {
	case whiteCustom:
		return c.whiteXY
	case whiteE:
		return xy{1. / 3, 1. / 3}
	case whiteDCI:
		return xy{0.314, 0.351}
	}
	return xy{0.3127, 0.3290}
}

func (c *colorEncoding) primariesOf() [3]xy {
	switch c.primaries {
	case primariesCustom:
		return c.rgb
	case primaries2100:
		return [3]xy{{0.708, 0.292}, {0.170, 0.797}, {0.131, 0.046}}
	case primariesP3:
		return [3]xy{{0.680, 0.320}, {0.265, 0.690}, {0.150, 0.060}}
	}
	return [3]xy{{0.639998686, 0.330010138}, {0.300003784, 0.600003357}, {0.150002046, 0.059997204}}
}

func (w xy) xyz() vec3 {
	if w.y <= 0 || w.y > 1 || w.x < 0 || w.x > 1 {
		fail("white point")
	}
	return vec3{w.x / w.y, 1, (1 - w.x - w.y) / w.y}
}

// toXYZ is the matrix from linear RGB.
func toXYZ(rgb [3]xy, white xy) mat3 {
	var p mat3
	for i, c := range rgb {
		p[0][i], p[1][i], p[2][i] = c.x, c.y, 1-c.x-c.y
	}
	scale := p.inverse().apply(white.xyz())
	for i := range p {
		for j := range p[i] {
			p[i][j] *= scale[j]
		}
	}
	return p
}

// adaptToD50 is the Bradford transform.
func adaptToD50(white xy) mat3 {
	bradford := mat3{{0.8951, 0.2664, -0.1614}, {-0.7502, 1.7135, 0.0367}, {0.0389, -0.0685, 1.0296}}
	from := bradford.apply(white.xyz())
	to := bradford.apply(vec3{0.96422, 1, 0.82521})
	var scale mat3
	for i := range scale {
		if from[i] == 0 {
			fail("white point")
		}
		scale[i][i] = to[i] / from[i]
	}
	return bradford.inverse().mul(scale).mul(bradford)
}

// colorOut turns what frames hold into the colors of the picture.
type colorOut struct {
	matrix   [9]float32 // from mixed cone signals to linear
	bias     [3]float32
	biasRoot [3]float32
	encode   func(rgb *[3][]float32)
	xyb      bool // the picture itself is to be XYB
}

// target is what an XYB picture is turned into: its own encoding, or sRGB when
// that is a profile.
func (h *imageHeader) target() colorEncoding {
	c := h.color
	gray := c.space == spaceGray
	if c.icc || c.space == spaceUnknown || gray && c.white != whiteD65 {
		c = colorEncoding{white: whiteD65, primaries: primariesSRGB, transfer: transferSRGB, intent: c.intent}
		if gray {
			c.space = spaceGray
		}
	}
	return c
}

func (h *imageHeader) colorOut() *colorOut {
	o := &colorOut{bias: h.opsinBias}
	for i, b := range o.bias {
		o.biasRoot[i] = float32(math.Cbrt(float64(b)))
	}
	c := h.target()
	if c.space == spaceXYB {
		o.xyb = true
		return o
	}
	var m mat3
	for i, v := range h.opsin {
		m[i/3][i%3] = float64(v)
	}
	luminance := vec3{0.2126, 0.7152, 0.0722}
	if c.space != spaceGray && (c.primaries != primariesSRGB || c.white != whiteD65) {
		srgb := colorEncoding{white: whiteD65, primaries: primariesSRGB}
		from := adaptToD50(srgb.whitePoint()).mul(toXYZ(srgb.primariesOf(), srgb.whitePoint()))
		own := toXYZ(c.primariesOf(), c.whitePoint())
		luminance = own[1]
		m = adaptToD50(c.whitePoint()).mul(own).inverse().mul(from).mul(m)
	}
	if c.space == spaceGray {
		m = mat3{luminance, luminance, luminance}.mul(m)
	}
	for i := range o.matrix {
		o.matrix[i] = float32(m[i/3][i%3] * 255 / float64(h.intensity))
	}
	o.encode = c.encoder(float64(h.intensity), luminance)
	return o
}

// encoder returns the transfer function for rows of linear light.
func (c *colorEncoding) encoder(intensity float64, luminance vec3) func(*[3][]float32) {
	each := func(f func(float32) float32) func(*[3][]float32) { return newCurve(f).rows }
	power := func(p float64) func(*[3][]float32) {
		return each(func(v float32) float32 {
			if v <= 1e-5 {
				return 0
			}
			return float32(math.Pow(float64(v), p))
		})
	}
	switch c.transfer {
	case transferLinear:
		return func(*[3][]float32) {}
	case transfer709:
		return each(func(v float32) float32 {
			if v <= 0.018 {
				return 4.5 * v
			}
			return float32(1.099*math.Pow(float64(v), 0.45) - 0.099)
		})
	case transferPQ:
		return each(func(v float32) float32 {
			return float32(math.Copysign(encodePQ(math.Abs(float64(v))*intensity/10000), float64(v)))
		})
	case transferDCI:
		return power(1 / 2.6)
	case transferGamma:
		return power(c.gamma)
	case transferHLG:
		exponent := 1/1.2*math.Pow(1.111, -math.Log2(intensity/1000)) - 1
		encode := each(func(v float32) float32 { return float32(math.Copysign(encodeHLG(math.Abs(float64(v))), float64(v))) })
		if math.Abs(exponent) <= 0.01 {
			return encode
		}
		return func(rgb *[3][]float32) {
			for x := range rgb[0] {
				y := luminance[0]*float64(rgb[0][x]) + luminance[1]*float64(rgb[1][x]) + luminance[2]*float64(rgb[2][x])
				ratio := float32(0) // darker than black
				if y > 0 {
					// In the dark the power has no bound, and would make light of
					// what are errors.
					ratio = float32(math.Pow(max(y, 1e-6), exponent))
				}
				for c := range rgb {
					rgb[c][x] *= ratio
				}
			}
			encode(rgb)
		}
	}
	return curveSRGB().rows
}

// A curve is a transfer function as a table, because powers and logarithms
// take many times longer than all the rest of a pixel. Every power of two from
// 1/2^curveLow to 2^curveHigh has 256 steps with straight lines between them,
// which keeps the error of a power below a millionth of the value.
type curve struct {
	f     func(float32) float32
	zero  float32
	table [(curveLow+curveHigh)<<8 + 1]float32
}

const (
	curveLow   = 20
	curveHigh  = 3
	curveFirst = (127 - curveLow) << 8
)

var curveSRGB = sync.OnceValue(func() *curve { return newCurve(encodeSRGB) })

func newCurve(f func(float32) float32) *curve {
	c := &curve{f: f, zero: f(0)}
	for i := range c.table {
		c.table[i] = f(math.Float32frombits(uint32(curveFirst+i) << 15))
	}
	return c
}

func (c *curve) rows(rgb *[3][]float32) {
	for _, row := range rgb {
		for x, v := range row {
			bits := math.Float32bits(v)
			if i := bits>>15 - curveFirst; i < uint32(len(c.table)-1) {
				a := c.table[i]
				row[x] = a + (c.table[i+1]-a)*(float32(bits&(1<<15-1))*(1./(1<<15)))
			} else if v == 0 {
				row[x] = c.zero
			} else {
				row[x] = c.f(v)
			}
		}
	}
}

func encodePQ(v float64) float64 {
	const (
		m1 = 2610. / 16384
		m2 = 2523. / 4096 * 128
		c1 = 3424. / 4096
		c2 = 2413. / 4096 * 32
		c3 = 2392. / 4096 * 32
	)
	p := math.Pow(v, m1)
	return math.Pow((c1+p*c2)/(1+p*c3), m2)
}

func encodeHLG(v float64) float64 {
	const a = 0.17883277
	const b = 1 - 4*a
	if v <= 1./12 {
		return math.Sqrt(3 * v)
	}
	return a*math.Log(12*v-b) + 0.5599107295
}

func encodeSRGB(v float32) float32 {
	if v < 0 {
		return -encodeSRGB(-v)
	}
	if v <= 0.0031308 {
		return v * 12.92
	}
	return float32(1.055*math.Pow(float64(v), 1/2.4) - 0.055)
}

// xybRows turns rows of XYB into linear RGB, or into the numbers that files in
// XYB have.
func (o *colorOut) xybRows(p *[3][]float32) {
	xs, ys, bs := p[0], p[1], p[2]
	ys, bs = ys[:len(xs)], bs[:len(xs)]
	if o.xyb {
		for i, x := range xs {
			y, b := ys[i], bs[i]
			xs[i] = (x + 0.015386134) * 22.995788804
			ys[i] = y * 1.183000077
			bs[i] = (b - y + 0.27770459) * 1.502141333
		}
		return
	}
	m := &o.matrix
	for i, x := range xs {
		y := ys[i]
		r, g, b := y+x-o.biasRoot[0], y-x-o.biasRoot[1], bs[i]-o.biasRoot[2]
		r = r*r*r + o.bias[0]
		g = g*g*g + o.bias[1]
		b = b*b*b + o.bias[2]
		xs[i] = m[0]*r + m[1]*g + m[2]*b
		ys[i] = m[3]*r + m[4]*g + m[5]*b
		bs[i] = m[6]*r + m[7]*g + m[8]*b
	}
}

// ycbcrRows turns rows of Cb, Y and Cr into RGB.
func ycbcrRows(p *[3][]float32) {
	cbs, ys, crs := p[0], p[1], p[2]
	ys, crs = ys[:len(cbs)], crs[:len(cbs)]
	for i, cb := range cbs {
		y, cr := ys[i]+128./255, crs[i]
		cbs[i] = y + 1.402*cr
		ys[i] = y - 0.114*1.772/0.587*cb - 0.299*1.402/0.587*cr
		crs[i] = y + 1.772*cb
	}
}
