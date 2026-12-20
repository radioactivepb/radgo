// Package colorspace converts sRGB colours to and from the cylindrical
// and perceptual models colour pickers and CSS use (HSV, HSL, HWB,
// OKLab, OKLCH, CIE Lab and LCH), and parses and formats CSS colours
// (CSS Color Module Level 4: hex, named colours, rgb(), hsl(), hwb(),
// lab(), lch(), oklab(), oklch()).
//
// Colours are float64 values with straight (not premultiplied) alpha.
// RGB channels are gamma-encoded sRGB in [0, 1]; conversions to RGB may
// fall outside that range for colours sRGB cannot show, and Clip brings
// them back. Hues are in degrees, [0, 360).
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package colorspace

import (
	"image/color"
	"math"
)

// RGB is a gamma-encoded sRGB colour; channels are nominally 0 to 1.
type RGB struct{ R, G, B, Alpha float64 }

// HSV is hue (degrees), saturation and value (0 to 1).
type HSV struct{ H, S, V, Alpha float64 }

// HSL is hue (degrees), saturation and lightness (0 to 1).
type HSL struct{ H, S, L, Alpha float64 }

// HWB is hue (degrees), whiteness and blackness (0 to 1).
type HWB struct{ H, W, B, Alpha float64 }

// OKLab is Björn Ottosson's perceptual colour space: lightness 0 to 1
// and the a and b axes (roughly -0.4 to 0.4).
type OKLab struct{ L, A, B, Alpha float64 }

// OKLCH is OKLab in polar form: lightness, chroma and hue (degrees).
type OKLCH struct{ L, C, H, Alpha float64 }

// Lab is CIE L*a*b* (D50, as in CSS): lightness 0 to 100, a and b axes.
type Lab struct{ L, A, B, Alpha float64 }

// LCH is CIE Lab in polar form: lightness, chroma and hue (degrees).
type LCH struct{ L, C, H, Alpha float64 }

// FromColor converts any image/color value.
func FromColor(c color.Color) RGB {
	n := color.NRGBAModel.Convert(c).(color.NRGBA)
	return RGB{float64(n.R) / 255, float64(n.G) / 255, float64(n.B) / 255, float64(n.A) / 255}
}

// NRGBA returns the colour as 8-bit channels, clipped and rounded to
// nearest.
func (c RGB) NRGBA() color.NRGBA {
	q := func(v float64) uint8 {
		if !(v > 0) { // also NaN
			return 0
		}
		if v >= 1 {
			return 255
		}
		return uint8(math.Floor(v*255 + 0.5))
	}
	return color.NRGBA{q(c.R), q(c.G), q(c.B), q(c.Alpha)}
}

// RGBA implements color.Color.
func (c RGB) RGBA() (r, g, b, a uint32) { return c.NRGBA().RGBA() }

// InGamut reports whether every channel is in [0, 1], allowing 1e-9 for
// rounding error in conversions (white converted from another space can
// land at 1.0000000000000011).
func (c RGB) InGamut() bool {
	const eps = 1e-9
	in := func(v float64) bool { return v >= -eps && v <= 1+eps }
	return in(c.R) && in(c.G) && in(c.B)
}

// Clip clamps the channels to [0, 1].
func (c RGB) Clip() RGB {
	cl := func(v float64) float64 {
		if !(v > 0) {
			return 0
		}
		return min(v, 1)
	}
	return RGB{cl(c.R), cl(c.G), cl(c.B), cl(c.Alpha)}
}

func normHue(h float64) float64 {
	if math.IsNaN(h) || math.IsInf(h, 0) {
		return 0
	}
	h = math.Mod(h, 360)
	if h < 0 {
		h += 360
	}
	if h >= 360 || h == 0 {
		// -1e-20+360 rounds to 360, and Mod(-360, 360) is -0.
		return 0
	}
	return h
}

// hueOf returns the hue of an RGB colour with max mx and range d > 0.
func hueOf(c RGB, mx, d float64) float64 {
	var h float64
	switch mx {
	case c.R:
		h = (c.G - c.B) / d
	case c.G:
		h = (c.B-c.R)/d + 2
	default:
		h = (c.R-c.G)/d + 4
	}
	return normHue(h * 60)
}

// HSV converts to HSV. Greys get hue 0.
func (c RGB) HSV() HSV {
	mx, mn := max(c.R, c.G, c.B), min(c.R, c.G, c.B)
	d := mx - mn
	h := HSV{V: mx, Alpha: c.Alpha}
	if d > 0 {
		h.H = hueOf(c, mx, d)
	}
	if mx > 0 {
		h.S = d / mx
	}
	return h
}

// RGB converts to sRGB.
func (h HSV) RGB() RGB {
	f := func(n float64) float64 {
		k := math.Mod(n+normHue(h.H)/60, 6)
		return h.V - h.V*h.S*max(0, min(k, 4-k, 1))
	}
	return RGB{f(5), f(3), f(1), h.Alpha}
}

// HSL converts to HSL. Greys get hue 0.
func (c RGB) HSL() HSL {
	mx, mn := max(c.R, c.G, c.B), min(c.R, c.G, c.B)
	d := mx - mn
	h := HSL{L: (mx + mn) / 2, Alpha: c.Alpha}
	if d > 0 {
		h.H = hueOf(c, mx, d)
		if h.L > 0 && h.L < 1 {
			h.S = (mx - h.L) / min(h.L, 1-h.L)
		}
	}
	return h
}

// RGB converts to sRGB.
func (h HSL) RGB() RGB {
	a := h.S * min(h.L, 1-h.L)
	f := func(n float64) float64 {
		k := math.Mod(n+normHue(h.H)/30, 12)
		return h.L - a*max(-1, min(k-3, 9-k, 1))
	}
	return RGB{f(0), f(8), f(4), h.Alpha}
}

// HWB converts to HWB.
func (c RGB) HWB() HWB {
	hsv := c.HSV()
	return HWB{H: hsv.H, W: min(c.R, c.G, c.B), B: 1 - max(c.R, c.G, c.B), Alpha: c.Alpha}
}

// RGB converts to sRGB. Whiteness and blackness adding up to more than
// 1 give a grey, as in CSS.
func (h HWB) RGB() RGB {
	w, b := h.W, h.B
	if w+b >= 1 {
		g := w / (w + b)
		return RGB{g, g, g, h.Alpha}
	}
	c := HSV{H: h.H, S: 1, V: 1}.RGB()
	f := func(v float64) float64 { return v*(1-w-b) + w }
	return RGB{f(c.R), f(c.G), f(c.B), h.Alpha}
}

// --- linear light ---

func toLinear(v float64) float64 {
	a := math.Abs(v)
	if a <= 0.04045 {
		return v / 12.92
	}
	return math.Copysign(math.Pow((a+0.055)/1.055, 2.4), v)
}

func fromLinear(v float64) float64 {
	a := math.Abs(v)
	if a <= 0.0031308 {
		return v * 12.92
	}
	return math.Copysign(1.055*math.Pow(a, 1/2.4)-0.055, v)
}

// Linear returns the linear-light sRGB channels.
func (c RGB) Linear() (r, g, b float64) { return toLinear(c.R), toLinear(c.G), toLinear(c.B) }

// FromLinear makes a colour from linear-light sRGB channels.
func FromLinear(r, g, b, alpha float64) RGB {
	return RGB{fromLinear(r), fromLinear(g), fromLinear(b), alpha}
}

// Luminance returns the relative luminance (WCAG): 0 for black, 1 for
// white.
func (c RGB) Luminance() float64 {
	r, g, b := c.Linear()
	return 0.2126*r + 0.7152*g + 0.0722*b
}

// Contrast returns the WCAG contrast ratio of two colours, 1 to 21.
func Contrast(a, b RGB) float64 {
	la, lb := a.Luminance(), b.Luminance()
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// --- OKLab ---

type mat3 [3][3]float64

func (m *mat3) mul(x, y, z float64) (float64, float64, float64) {
	return m[0][0]*x + m[0][1]*y + m[0][2]*z,
		m[1][0]*x + m[1][1]*y + m[1][2]*z,
		m[2][0]*x + m[2][1]*y + m[2][2]*z
}

func (m *mat3) times(n *mat3) mat3 {
	var r mat3
	for i := range r {
		for j := range r[i] {
			r[i][j] = m[i][0]*n[0][j] + m[i][1]*n[1][j] + m[i][2]*n[2][j]
		}
	}
	return r
}

func (m *mat3) inverse() mat3 {
	a := m
	det := a[0][0]*(a[1][1]*a[2][2]-a[1][2]*a[2][1]) -
		a[0][1]*(a[1][0]*a[2][2]-a[1][2]*a[2][0]) +
		a[0][2]*(a[1][0]*a[2][1]-a[1][1]*a[2][0])
	var r mat3
	r[0][0] = (a[1][1]*a[2][2] - a[1][2]*a[2][1]) / det
	r[0][1] = (a[0][2]*a[2][1] - a[0][1]*a[2][2]) / det
	r[0][2] = (a[0][1]*a[1][2] - a[0][2]*a[1][1]) / det
	r[1][0] = (a[1][2]*a[2][0] - a[1][0]*a[2][2]) / det
	r[1][1] = (a[0][0]*a[2][2] - a[0][2]*a[2][0]) / det
	r[1][2] = (a[0][2]*a[1][0] - a[0][0]*a[1][2]) / det
	r[2][0] = (a[1][0]*a[2][1] - a[1][1]*a[2][0]) / det
	r[2][1] = (a[0][1]*a[2][0] - a[0][0]*a[2][1]) / det
	r[2][2] = (a[0][0]*a[1][1] - a[0][1]*a[1][0]) / det
	return r
}

// The OKLab matrices as CSS Color 4 gives them: XYZ (D65) to LMS, and
// cube-rooted LMS to OKLab. They are the high-precision versions that
// map the D65 white of sRGB to L = 1, a = b = 0 to within rounding;
// Ottosson's original sRGB-to-LMS matrix, rounded to ten digits, leaves
// white about 1e-7 out of gamut and oklab(1 0 0) off #ffffff. The sRGB
// to LMS matrix and the inverses are computed.
var (
	xyzToLMS = mat3{
		{0.8190224379967030, 0.3619062600528904, -0.1288737815209879},
		{0.0329836539323885, 0.9292868615863434, 0.0361446663506424},
		{0.0481771893596242, 0.2642395317527308, 0.6335478284694309},
	}
	okM1 = xyzToLMS.times(&srgbToXYZ)
	okM2 = mat3{
		{0.2104542683093140, 0.7936177747023054, -0.0040720430116193},
		{1.9779985324311684, -2.4285922420485799, 0.4505937096174110},
		{0.0259040424655478, 0.7827717124575296, -0.8086757549230774},
	}
	okM1inv = okM1.inverse()
	okM2inv = okM2.inverse()
)

// OKLab converts to OKLab.
func (c RGB) OKLab() OKLab {
	l, m, s := okM1.mul(c.Linear())
	L, a, b := okM2.mul(math.Cbrt(l), math.Cbrt(m), math.Cbrt(s))
	return OKLab{L: L, A: a, B: b, Alpha: c.Alpha}
}

// RGB converts to sRGB; the result may be out of gamut.
func (o OKLab) RGB() RGB {
	l, m, s := okM2inv.mul(o.L, o.A, o.B)
	r, g, b := okM1inv.mul(l*l*l, m*m*m, s*s*s)
	return FromLinear(r, g, b, o.Alpha)
}

// OKLCH converts to polar form.
func (o OKLab) OKLCH() OKLCH {
	return OKLCH{L: o.L, C: math.Hypot(o.A, o.B), H: normHue(math.Atan2(o.B, o.A) * 180 / math.Pi), Alpha: o.Alpha}
}

// OKLab converts to rectangular form.
func (o OKLCH) OKLab() OKLab {
	h := o.H * math.Pi / 180
	return OKLab{L: o.L, A: o.C * math.Cos(h), B: o.C * math.Sin(h), Alpha: o.Alpha}
}

// OKLCH converts to OKLCH.
func (c RGB) OKLCH() OKLCH { return c.OKLab().OKLCH() }

// RGB converts to sRGB; the result may be out of gamut.
func (o OKLCH) RGB() RGB { return o.OKLab().RGB() }

// --- CIE Lab (D50) ---

const labE, labK = 216.0 / 24389, 24389.0 / 27

var d50 = [3]float64{0.3457 / 0.3585, 1, (1 - 0.3457 - 0.3585) / 0.3585}

// CSS Color 4's linear sRGB to XYZ (D65) matrix and Bradford D65 to
// D50 adaptation; inverses are computed.
var (
	srgbToXYZ = mat3{
		{0.41239079926595934, 0.357584339383878, 0.1804807884018343},
		{0.21263900587151027, 0.715168678767756, 0.07219231536073371},
		{0.01933081871559182, 0.11919477979462598, 0.9505321522496607},
	}
	d65ToD50 = mat3{
		{1.0479297925449969, 0.022946870601609652, -0.05019226628920524},
		{0.02962780877005599, 0.9904344267538799, -0.017073799063418826},
		{-0.009243040646204504, 0.015055191490298152, 0.7518742814281371},
	}
	xyzToSRGB = srgbToXYZ.inverse()
	d50ToD65  = d65ToD50.inverse()
)

// Lab converts to CIE Lab with a D50 white, via Bradford adaptation, as
// CSS does.
func (c RGB) Lab() Lab {
	x, y, z := d65ToD50.mul(srgbToXYZ.mul(c.Linear()))
	f := func(t float64) float64 {
		if t > labE {
			return math.Cbrt(t)
		}
		return (labK*t + 16) / 116
	}
	fx, fy, fz := f(x/d50[0]), f(y/d50[1]), f(z/d50[2])
	return Lab{L: 116*fy - 16, A: 500 * (fx - fy), B: 200 * (fy - fz), Alpha: c.Alpha}
}

// RGB converts to sRGB; the result may be out of gamut.
func (l Lab) RGB() RGB {
	fy := (l.L + 16) / 116
	fx := l.A/500 + fy
	fz := fy - l.B/200
	inv := func(f float64) float64 {
		if f*f*f > labE {
			return f * f * f
		}
		return (116*f - 16) / labK
	}
	y := l.L / labK
	if l.L > labK*labE {
		y = fy * fy * fy
	}
	r, g, b := xyzToSRGB.mul(d50ToD65.mul(inv(fx)*d50[0], y*d50[1], inv(fz)*d50[2]))
	return FromLinear(r, g, b, l.Alpha)
}

// LCH converts to polar form.
func (l Lab) LCH() LCH {
	return LCH{L: l.L, C: math.Hypot(l.A, l.B), H: normHue(math.Atan2(l.B, l.A) * 180 / math.Pi), Alpha: l.Alpha}
}

// Lab converts to rectangular form.
func (l LCH) Lab() Lab {
	h := l.H * math.Pi / 180
	return Lab{L: l.L, A: l.C * math.Cos(h), B: l.C * math.Sin(h), Alpha: l.Alpha}
}

// LCH converts to CIE LCH.
func (c RGB) LCH() LCH { return c.Lab().LCH() }

// RGB converts to sRGB; the result may be out of gamut.
func (l LCH) RGB() RGB { return l.Lab().RGB() }

// MapToGamut brings a colour into sRGB the way CSS Color 4 maps colours
// for display: it lowers OKLCH chroma, keeping lightness and hue, until
// clipping the rest changes the colour by less than a just noticeable
// difference (ΔE OK 0.02). Colours already in gamut are returned as
// they are. This keeps hue and lightness where Clip can shift them.
func (c RGB) MapToGamut() RGB {
	if c.InGamut() {
		return c
	}
	o := c.OKLCH()
	if o.L >= 1 {
		return RGB{1, 1, 1, c.Alpha}
	}
	if o.L <= 0 {
		return RGB{0, 0, 0, c.Alpha}
	}
	const jnd, eps = 0.02, 0.0001
	deltaE := func(a, b OKLab) float64 {
		return math.Sqrt((a.L-b.L)*(a.L-b.L) + (a.A-b.A)*(a.A-b.A) + (a.B-b.B)*(a.B-b.B))
	}
	cur := o
	clipped := cur.RGB().Clip()
	if deltaE(clipped.OKLab(), cur.OKLab()) < jnd {
		return clipped
	}
	lo, hi, loIn := 0.0, o.C, true
	for hi-lo > eps {
		cur.C = (lo + hi) / 2
		rgb := cur.RGB()
		if loIn && rgb.InGamut() {
			lo = cur.C
			continue
		}
		clipped = rgb.Clip()
		e := deltaE(clipped.OKLab(), cur.OKLab())
		if e < jnd {
			if jnd-e < eps {
				return clipped
			}
			loIn = false
			lo = cur.C
		} else {
			hi = cur.C
		}
	}
	return clipped
}
