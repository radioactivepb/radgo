package css

import "math"

// ColorSpace names a color space of CSS Color 4: the predefined RGB and
// XYZ spaces of color(), the Lab family, and HSL and HWB (forms of
// sRGB).
type ColorSpace uint8

// Color spaces. Component ranges follow CSS: RGB and XYZ components are
// nominally 0..1; Lab L is 0..100 and a, b about ±125; LCH C is 0..150;
// OKLab L is 0..1 and a, b about ±0.4; hues are degrees; HSL saturation
// and lightness and HWB whiteness and blackness are 0..100.
const (
	SRGB ColorSpace = iota
	SRGBLinear
	DisplayP3
	DisplayP3Linear
	A98RGB
	ProPhotoRGB
	Rec2020
	XYZD50
	XYZD65
	Lab
	LCH
	OKLab
	OKLCH
	HSL
	HWB
	numColorSpaces
)

var colorSpaceNames = [...]string{
	SRGB: "srgb", SRGBLinear: "srgb-linear", DisplayP3: "display-p3",
	DisplayP3Linear: "display-p3-linear", A98RGB: "a98-rgb", ProPhotoRGB: "prophoto-rgb",
	Rec2020: "rec2020", XYZD50: "xyz-d50", XYZD65: "xyz-d65", Lab: "lab", LCH: "lch",
	OKLab: "oklab", OKLCH: "oklch", HSL: "hsl", HWB: "hwb",
}

// String returns the space's CSS name ("display-p3", "oklch").
func (s ColorSpace) String() string {
	if s < numColorSpaces {
		return colorSpaceNames[s]
	}
	return "ColorSpace(?)"
}

// ParseColorSpace looks up a color space by its CSS name, ASCII
// case-insensitively. "xyz" is an alias of "xyz-d65".
func ParseColorSpace(name string) (ColorSpace, bool) {
	if asciiEqualFold(name, "xyz") {
		return XYZD65, true
	}
	for i, n := range colorSpaceNames {
		if asciiEqualFold(name, n) {
			return ColorSpace(i), true
		}
	}
	return 0, false
}

// predefined reports whether s is one of the spaces color() accepts.
func (s ColorSpace) predefined() bool { return s <= XYZD65 }

// polar reports the index of the hue component, or -1.
func (s ColorSpace) hueIndex() int {
	switch s {
	case LCH, OKLCH:
		return 2
	case HSL, HWB:
		return 0
	}
	return -1
}

// isRGB reports whether s is an RGB space with a [0, 1] gamut.
func (s ColorSpace) isRGB() bool { return s <= Rec2020 || s == HSL || s == HWB }

type vec3 = [3]float64

func mul(m *[3][3]float64, v vec3) vec3 {
	return vec3{
		m[0][0]*v[0] + m[0][1]*v[1] + m[0][2]*v[2],
		m[1][0]*v[0] + m[1][1]*v[1] + m[1][2]*v[2],
		m[2][0]*v[0] + m[2][1]*v[1] + m[2][2]*v[2],
	}
}

// Matrices from the CSS Color 4 sample code.
var (
	srgbToXYZ = [3][3]float64{
		{506752.0 / 1228815, 87881.0 / 245763, 12673.0 / 70218},
		{87098.0 / 409605, 175762.0 / 245763, 12673.0 / 175545},
		{7918.0 / 409605, 87881.0 / 737289, 1001167.0 / 1053270},
	}
	xyzToSRGB = [3][3]float64{
		{12831.0 / 3959, -329.0 / 214, -1974.0 / 3959},
		{-851781.0 / 878810, 1648619.0 / 878810, 36519.0 / 878810},
		{705.0 / 12673, -2585.0 / 12673, 705.0 / 667},
	}
	p3ToXYZ = [3][3]float64{
		{608311.0 / 1250200, 189793.0 / 714400, 198249.0 / 1000160},
		{35783.0 / 156275, 247089.0 / 357200, 198249.0 / 2500400},
		{0, 32229.0 / 714400, 5220557.0 / 5000800},
	}
	xyzToP3 = [3][3]float64{
		{446124.0 / 178915, -333277.0 / 357830, -72051.0 / 178915},
		{-14852.0 / 17905, 63121.0 / 35810, 423.0 / 17905},
		{11844.0 / 330415, -50337.0 / 660830, 316169.0 / 330415},
	}
	prophotoToXYZ50 = [3][3]float64{
		{0.79776664490064230, 0.13518129740053308, 0.03134773412839220},
		{0.28807482881940130, 0.71183523424187300, 0.00008993693872564},
		{0, 0, 0.82510460251046020},
	}
	xyz50ToProphoto = [3][3]float64{
		{1.34578688164715830, -0.25557208737979464, -0.05110186497554526},
		{-0.54463070512490190, 1.50824774284514680, 0.02052744743642139},
		{0, 0, 1.21196754563894520},
	}
	a98ToXYZ = [3][3]float64{
		{573536.0 / 994567, 263643.0 / 1420810, 187206.0 / 994567},
		{591459.0 / 1989134, 6239551.0 / 9945670, 374412.0 / 4972835},
		{53769.0 / 1989134, 351524.0 / 4972835, 4929758.0 / 4972835},
	}
	xyzToA98 = [3][3]float64{
		{1829569.0 / 896150, -506331.0 / 896150, -308931.0 / 896150},
		{-851781.0 / 878810, 1648619.0 / 878810, 36519.0 / 878810},
		{16779.0 / 1248040, -147721.0 / 1248040, 1266979.0 / 1248040},
	}
	rec2020ToXYZ = [3][3]float64{
		{63426534.0 / 99577255, 20160776.0 / 139408157, 47086771.0 / 278816314},
		{26158966.0 / 99577255, 472592308.0 / 697040785, 8267143.0 / 139408157},
		{0, 19567812.0 / 697040785, 295819943.0 / 278816314},
	}
	xyzToRec2020 = [3][3]float64{
		{30757411.0 / 17917100, -6372589.0 / 17917100, -4539589.0 / 17917100},
		{-19765991.0 / 29648200, 47925759.0 / 29648200, 467509.0 / 29648200},
		{792561.0 / 44930125, -1921689.0 / 44930125, 42328811.0 / 44930125},
	}
	d65ToD50 = [3][3]float64{
		{1.0479297925449969, 0.022946870601609652, -0.05019226628920524},
		{0.02962780877005599, 0.9904344267538799, -0.017073799063418826},
		{-0.009243040646204504, 0.015055191490298152, 0.7518742814281371},
	}
	d50ToD65 = [3][3]float64{
		{0.955473421488075, -0.02309845494876471, 0.06325924320057072},
		{-0.0283697093338637, 1.0099953980813041, 0.021041441191917323},
		{0.012314014864481998, -0.020507649298898964, 1.330365926242124},
	}
	xyzToLMS = [3][3]float64{
		{0.8190224379967030, 0.3619062600528904, -0.1288737815209879},
		{0.0329836539323885, 0.9292868615863434, 0.0361446663506424},
		{0.0481771893596242, 0.2642395317527308, 0.6335478284694309},
	}
	lmsToOKLab = [3][3]float64{
		{0.2104542683093140, 0.7936177747023054, -0.0040720430116193},
		{1.9779985324311684, -2.4285922420485799, 0.4505937096174110},
		{0.0259040424655478, 0.7827717124575296, -0.8086757549230774},
	}
	lmsToXYZ = [3][3]float64{
		{1.2268798758459243, -0.5578149944602171, 0.2813910456659647},
		{-0.0405757452148008, 1.1122868032803170, -0.0717110580655164},
		{-0.0763729366746601, -0.4214933324022432, 1.5869240198367816},
	}
	oklabToLMS = [3][3]float64{
		{1, 0.3963377773761749, 0.2158037573099136},
		{1, -0.1055613458156586, -0.0638541728258133},
		{1, -0.0894841775298119, -1.2914855480194092},
	}
	d50White = vec3{0.3457 / 0.3585, 1, (1 - 0.3457 - 0.3585) / 0.3585}
)

func mapv(v vec3, f func(float64) float64) vec3 { return vec3{f(v[0]), f(v[1]), f(v[2])} }

func signed(f func(float64) float64) func(float64) float64 {
	return func(x float64) float64 {
		if x < 0 {
			return -f(-x)
		}
		return f(x)
	}
}

var (
	linSRGB = signed(func(x float64) float64 {
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	})
	gamSRGB = signed(func(x float64) float64 {
		if x > 0.0031308 {
			return 1.055*math.Pow(x, 1/2.4) - 0.055
		}
		return 12.92 * x
	})
	linProPhoto = signed(func(x float64) float64 {
		if x <= 16.0/512 {
			return x / 16
		}
		return math.Pow(x, 1.8)
	})
	gamProPhoto = signed(func(x float64) float64 {
		if x >= 1.0/512 {
			return math.Pow(x, 1/1.8)
		}
		return 16 * x
	})
	linA98     = signed(func(x float64) float64 { return math.Pow(x, 563.0/256) })
	gamA98     = signed(func(x float64) float64 { return math.Pow(x, 256.0/563) })
	lin2020    = signed(func(x float64) float64 { return math.Pow(x, 2.4) })
	gam2020    = signed(func(x float64) float64 { return math.Pow(x, 1/2.4) })
	labEpsilon = 216.0 / 24389
	labKappa   = 24389.0 / 27
)

func hslToSRGB(c vec3) vec3 {
	h, s, l := c[0], c[1]/100, c[2]/100
	f := func(n float64) float64 {
		k := math.Mod(n+h/30, 12)
		if k < 0 {
			k += 12
		}
		a := s * math.Min(l, 1-l)
		return l - a*math.Max(-1, math.Min(math.Min(k-3, 9-k), 1))
	}
	return vec3{f(0), f(8), f(4)}
}

func hwbToSRGB(c vec3) vec3 {
	w, b := c[1]/100, c[2]/100
	if w+b >= 1 {
		g := w / (w + b)
		return vec3{g, g, g}
	}
	rgb := hslToSRGB(vec3{c[0], 100, 50})
	for i := range rgb {
		rgb[i] = rgb[i]*(1-w-b) + w
	}
	return rgb
}

func rgbHue(r, g, b, max, d float64) float64 {
	var h float64
	switch max {
	case r:
		h = (g - b) / d
		if g < b {
			h += 6
		}
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	h *= 60
	if h >= 360 {
		h -= 360
	}
	return h
}

// srgbToHSL returns HSL with a NaN hue when the hue is powerless.
func srgbToHSL(c vec3) vec3 {
	r, g, b := c[0], c[1], c[2]
	max, min := math.Max(r, math.Max(g, b)), math.Min(r, math.Min(g, b))
	h, s, l := math.NaN(), 0.0, (min+max)/2
	d := max - min
	const eps = 1e-5
	if d != 0 {
		if math.Abs(l) > eps && math.Abs(1-l) >= eps {
			s = (max - l) / math.Min(l, 1-l)
		}
		h = rgbHue(r, g, b, max, d)
	}
	if s < 0 {
		h += 180
		s = -s
	}
	if h >= 360 {
		h -= 360
	}
	if s <= eps {
		h, s = math.NaN(), 0
	}
	return vec3{h, s * 100, l * 100}
}

func srgbToHWB(c vec3) vec3 {
	r, g, b := c[0], c[1], c[2]
	max, min := math.Max(r, math.Max(g, b)), math.Min(r, math.Min(g, b))
	h := math.NaN()
	if d := max - min; d != 0 {
		h = rgbHue(r, g, b, max, d)
	}
	w, bl := min, 1-max
	if w+bl >= 1-1e-5 {
		h = math.NaN()
	}
	return vec3{h, w * 100, bl * 100}
}

func labToXYZ50(c vec3) vec3 {
	l116 := c[0] / 116
	f1 := l116 + 16.0/116
	f0 := f1 + c[1]/500
	f2 := f1 - c[2]/200
	var x, y, z float64
	if f0*f0*f0 > labEpsilon {
		x = f0 * f0 * f0
	} else {
		x = (l116 + c[1]/500) * (116 / labKappa)
	}
	if c[0] > labKappa*labEpsilon {
		y = math.Pow((c[0]+16)/116, 3)
	} else {
		y = c[0] / labKappa
	}
	if f2*f2*f2 > labEpsilon {
		z = f2 * f2 * f2
	} else {
		z = (l116 - c[2]/200) * (116 / labKappa)
	}
	return vec3{x * d50White[0], y * d50White[1], z * d50White[2]}
}

func xyz50ToLab(c vec3) vec3 {
	var f vec3
	for i := range c {
		v := c[i] / d50White[i]
		if v > labEpsilon {
			f[i] = math.Cbrt(v)
		} else {
			f[i] = (labKappa*v + 16) / 116
		}
	}
	return vec3{116*f[1] - 16, 500 * (f[0] - f[1]), 200 * (f[1] - f[2])}
}

func toPolar(c vec3, eps float64) vec3 {
	ch := math.Hypot(c[1], c[2])
	h := math.Atan2(c[2], c[1]) * 180 / math.Pi
	if h < 0 {
		h += 360
	}
	if ch <= eps {
		h = math.NaN()
	}
	return vec3{c[0], ch, h}
}

func fromPolar(c vec3) vec3 {
	h := c[2]
	if math.IsNaN(h) {
		h = 0
	}
	r := h * math.Pi / 180
	return vec3{c[0], c[1] * math.Cos(r), c[1] * math.Sin(r)}
}

// toXYZ65 converts components in space s to XYZ D65. NaN components
// (missing) count as 0.
func toXYZ65(s ColorSpace, c vec3) vec3 {
	c = mapv(c, func(x float64) float64 {
		if math.IsNaN(x) {
			return 0
		}
		return x
	})
	switch s {
	case SRGB:
		return mul(&srgbToXYZ, mapv(c, linSRGB))
	case SRGBLinear:
		return mul(&srgbToXYZ, c)
	case DisplayP3:
		return mul(&p3ToXYZ, mapv(c, linSRGB))
	case DisplayP3Linear:
		return mul(&p3ToXYZ, c)
	case A98RGB:
		return mul(&a98ToXYZ, mapv(c, linA98))
	case ProPhotoRGB:
		return mul(&d50ToD65, mul(&prophotoToXYZ50, mapv(c, linProPhoto)))
	case Rec2020:
		return mul(&rec2020ToXYZ, mapv(c, lin2020))
	case XYZD50:
		return mul(&d50ToD65, c)
	case XYZD65:
		return c
	case Lab:
		return mul(&d50ToD65, labToXYZ50(c))
	case LCH:
		return mul(&d50ToD65, labToXYZ50(fromPolar(c)))
	case OKLab:
		return mul(&lmsToXYZ, mapv(mul(&oklabToLMS, c), func(x float64) float64 { return x * x * x }))
	case OKLCH:
		return toXYZ65(OKLab, fromPolar(c))
	case HSL:
		return toXYZ65(SRGB, hslToSRGB(c))
	case HWB:
		return toXYZ65(SRGB, hwbToSRGB(c))
	}
	return c
}

// fromXYZ65 converts XYZ D65 to space s. Polar spaces give a NaN hue
// when it is powerless.
func fromXYZ65(s ColorSpace, c vec3) vec3 {
	switch s {
	case SRGB:
		return mapv(mul(&xyzToSRGB, c), gamSRGB)
	case SRGBLinear:
		return mul(&xyzToSRGB, c)
	case DisplayP3:
		return mapv(mul(&xyzToP3, c), gamSRGB)
	case DisplayP3Linear:
		return mul(&xyzToP3, c)
	case A98RGB:
		return mapv(mul(&xyzToA98, c), gamA98)
	case ProPhotoRGB:
		return mapv(mul(&xyz50ToProphoto, mul(&d65ToD50, c)), gamProPhoto)
	case Rec2020:
		return mapv(mul(&xyzToRec2020, c), gam2020)
	case XYZD50:
		return mul(&d65ToD50, c)
	case XYZD65:
		return c
	case Lab:
		return xyz50ToLab(mul(&d65ToD50, c))
	case LCH:
		return toPolar(xyz50ToLab(mul(&d65ToD50, c)), 0.0015)
	case OKLab:
		return mul(&lmsToOKLab, mapv(mul(&xyzToLMS, c), math.Cbrt))
	case OKLCH:
		return toPolar(fromXYZ65(OKLab, c), 0.000004)
	case HSL:
		return srgbToHSL(fromXYZ65(SRGB, c))
	case HWB:
		return srgbToHWB(fromXYZ65(SRGB, c))
	}
	return c
}

// convertComponents converts between spaces, skipping the XYZ hub
// between sRGB and its HSL and HWB forms so they stay exact.
func convertComponents(from, to ColorSpace, c vec3) vec3 {
	if from == to {
		return c
	}
	srgbForm := func(s ColorSpace) bool { return s == SRGB || s == HSL || s == HWB }
	if srgbForm(from) && srgbForm(to) {
		zero := mapv(c, func(x float64) float64 {
			if math.IsNaN(x) {
				return 0
			}
			return x
		})
		rgb := zero
		switch from {
		case HSL:
			rgb = hslToSRGB(zero)
		case HWB:
			rgb = hwbToSRGB(zero)
		}
		switch to {
		case HSL:
			return srgbToHSL(rgb)
		case HWB:
			return srgbToHWB(rgb)
		}
		return rgb
	}
	return fromXYZ65(to, toXYZ65(from, c))
}
