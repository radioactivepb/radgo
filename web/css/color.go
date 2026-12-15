package css

import (
	"errors"
	"math"
	"strconv"
	"strings"

	"git.radon.win/radon/radlib-go/v2/image/colorspace"
)

// A Color is an absolute color (CSS Color 4): three components in a
// color space plus alpha. A NaN component or alpha is missing (written
// "none"); conversions treat it as zero, and mixing takes the other
// color's value instead.
//
// Colors written in the legacy sRGB forms (hex, named colors, rgb(),
// hsl() and hwb()) serialize as rgb() or rgba() with 8-bit channels,
// as browsers do. Every other color keeps full precision and
// serializes in its own space.
type Color struct {
	Space ColorSpace
	C     [3]float64
	Alpha float64

	legacy bool   // 8-bit sRGB, serialized as rgb()/rgba()
	name   string // declared keyword (named or system color, "transparent")
}

// NewColor returns a color with the given components in space. NaN
// values are missing components.
func NewColor(space ColorSpace, c0, c1, c2, alpha float64) Color {
	return Color{Space: space, C: [3]float64{c0, c1, c2}, Alpha: alpha}
}

// RGB8 returns an opaque legacy sRGB color from 8-bit channels, the
// form hex colors and named colors take.
func RGB8(r, g, b, a uint8) Color {
	return Color{Space: SRGB, C: [3]float64{float64(r) / 255, float64(g) / 255, float64(b) / 255},
		Alpha: float64(a) / 255, legacy: true}
}

// Transparent is transparent black, the value of the "transparent"
// keyword.
var Transparent = Color{Space: SRGB, legacy: true}

// legacyRGB builds a legacy color from channels in 0..255 and alpha in
// 0..1, clamped (NaN counts as 0). Full precision is kept; String
// rounds to 8 bits as browsers do.
func legacyRGB(r, g, b, a float64) Color {
	q := func(v, max float64) float64 {
		switch {
		case math.IsNaN(v) || v <= 0:
			return 0
		case v >= max:
			return 1
		}
		return v / max
	}
	return Color{Space: SRGB, C: [3]float64{q(r, 255), q(g, 255), q(b, 255)}, Alpha: q(a, 1), legacy: true}
}

// Missing reports whether component i (0-2, or 3 for alpha) is missing.
func (c Color) Missing(i int) bool {
	if i == 3 {
		return math.IsNaN(c.Alpha)
	}
	return math.IsNaN(c.C[i])
}

// Convert returns c in another color space. Missing components count
// as zero; a hue that is powerless in the result (an achromatic color)
// is missing.
func (c Color) Convert(to ColorSpace) Color {
	if c.Space == to && !c.legacy {
		return c
	}
	out := Color{Space: to, C: convertComponents(c.Space, to, c.C), Alpha: c.Alpha}
	return out
}

// InGamut reports whether c lies within the gamut of an RGB space
// (sRGB-based spaces, display-p3, a98-rgb, prophoto-rgb, rec2020);
// other spaces have no gamut and always report true.
func (c Color) InGamut(space ColorSpace) bool {
	if !space.isRGB() {
		return true
	}
	if space == HSL || space == HWB {
		space = SRGB
	}
	v := convertComponents(c.Space, space, c.C)
	const eps = 0.000075
	for _, x := range v {
		if x < -eps || x > 1+eps {
			return false
		}
	}
	return true
}

// ToGamut maps c into the gamut of an RGB space with the CSS gamut
// mapping algorithm (CSS Color 4, 13.2): it lowers OKLCh chroma until
// the clipped color is within a just-noticeable difference. The result
// is in space. Spaces without a gamut return c converted.
func (c Color) ToGamut(space ColorSpace) Color {
	if space == HSL || space == HWB {
		space = SRGB
	}
	if !space.isRGB() {
		return c.Convert(space)
	}
	alpha := c.Alpha
	clip := func(v vec3) vec3 {
		return mapv(v, func(x float64) float64 {
			if math.IsNaN(x) { // from huge or infinite components
				return 0
			}
			return math.Max(0, math.Min(1, x))
		})
	}
	inGamut := func(v vec3) bool {
		for _, x := range v {
			if !(x >= -0.000075 && x <= 1.000075) { // NaN is out
				return false
			}
		}
		return true
	}
	ok := convertComponents(c.Space, OKLCH, c.C)
	if math.IsNaN(ok[2]) {
		ok[2] = 0
	}
	switch {
	case ok[0] >= 1:
		return Color{Space: space, C: convertComponents(OKLab, space, vec3{1, 0, 0}), Alpha: alpha}
	case ok[0] <= 0:
		return Color{Space: space, C: convertComponents(OKLab, space, vec3{0, 0, 0}), Alpha: alpha}
	}
	dest := convertComponents(c.Space, space, c.C)
	if inGamut(dest) {
		return Color{Space: space, C: clip(dest), Alpha: alpha}
	}
	const jnd, eps = 0.02, 0.0001
	deltaE := func(a, b vec3) float64 {
		x, y := convertComponents(OKLCH, OKLab, a), convertComponents(space, OKLab, b)
		return math.Sqrt((x[0]-y[0])*(x[0]-y[0]) + (x[1]-y[1])*(x[1]-y[1]) + (x[2]-y[2])*(x[2]-y[2]))
	}
	cur := ok
	clipped := clip(convertComponents(OKLCH, space, cur))
	if deltaE(cur, clipped) < jnd {
		return Color{Space: space, C: clipped, Alpha: alpha}
	}
	lo, hi, loInGamut := 0.0, cur[1], true
	if !(hi <= 1) {
		hi = 1 // infinite or NaN chroma; 1 is far outside every RGB gamut
	}
	for hi-lo > eps {
		cur[1] = (lo + hi) / 2
		d := convertComponents(OKLCH, space, cur)
		if loInGamut && inGamut(d) {
			lo = cur[1]
			continue
		}
		clipped = clip(d)
		e := deltaE(cur, clipped)
		if e < jnd {
			if jnd-e < eps {
				break
			}
			loInGamut = false
			lo = cur[1]
		} else {
			hi = cur[1]
		}
	}
	return Color{Space: space, C: clipped, Alpha: alpha}
}

// SRGB returns c as sRGB components in [0, 1], gamut-mapped, with
// missing components as zero and straight (not premultiplied) alpha.
func (c Color) SRGB() (r, g, b, a float64) {
	m := c.ToGamut(SRGB)
	a = c.Alpha
	if math.IsNaN(a) {
		a = 0
	}
	a = math.Max(0, math.Min(1, a))
	return m.C[0], m.C[1], m.C[2], a
}

// RGBA implements image/color.Color: alpha-premultiplied 16-bit sRGB,
// gamut-mapped.
func (c Color) RGBA() (r, g, b, a uint32) {
	fr, fg, fb, fa := c.SRGB()
	q := func(v float64) uint32 { return uint32(math.Round(v * fa * 0xffff)) }
	return q(fr), q(fg), q(fb), uint32(math.Round(fa * 0xffff))
}

// String serializes c as a computed color (CSS Color 4, 15): rgb() or
// rgba() for legacy sRGB, hsl() or hwb() when they keep a missing
// component, lab(), lch(), oklab() or oklch() for those spaces and
// color() for the rest.
func (c Color) String() string {
	var b strings.Builder
	alpha := func() {
		switch {
		case math.IsNaN(c.Alpha):
			b.WriteString(" / none")
		case c.Alpha < 1:
			b.WriteString(" / ")
			b.WriteString(colorNumber(math.Max(0, c.Alpha)))
		}
	}
	comps := func(suffix [3]string) {
		for i, v := range c.C {
			if i > 0 {
				b.WriteByte(' ')
			}
			if math.IsNaN(v) {
				b.WriteString("none")
			} else {
				b.WriteString(colorNumber(v))
				b.WriteString(suffix[i])
			}
		}
	}
	switch {
	case c.legacy:
		r, g, bl := legacyByte(c.C[0]), legacyByte(c.C[1]), legacyByte(c.C[2])
		a := legacyByte(c.Alpha)
		if a == 255 {
			b.WriteString("rgb(")
		} else {
			b.WriteString("rgba(")
		}
		b.WriteString(strconv.Itoa(r))
		b.WriteString(", ")
		b.WriteString(strconv.Itoa(g))
		b.WriteString(", ")
		b.WriteString(strconv.Itoa(bl))
		if a != 255 {
			b.WriteString(", ")
			b.WriteString(legacyAlpha(a))
		}
		b.WriteByte(')')
		return b.String()
	case c.Space == HSL || c.Space == HWB:
		b.WriteString(c.Space.String())
		b.WriteByte('(')
		comps([3]string{"", "%", "%"})
	case c.Space >= Lab && c.Space <= OKLCH:
		b.WriteString(c.Space.String())
		b.WriteByte('(')
		comps([3]string{})
	default:
		b.WriteString("color(")
		b.WriteString(c.Space.String())
		b.WriteByte(' ')
		comps([3]string{})
	}
	alpha()
	b.WriteByte(')')
	return b.String()
}

func legacyByte(v float64) int {
	switch {
	case math.IsNaN(v) || v <= 0:
		return 0
	case v >= 1:
		return 255
	}
	return int(math.Floor(v*255 + 0.5))
}

// legacyAlpha serializes an 8-bit alpha (CSS Color 4, 15.1.1): two
// decimals when they round-trip, else three.
func legacyAlpha(a int) string {
	for k := 0; k <= 100; k++ {
		if (k*255+50)/100 == a { // round(k * 2.55), half up
			return FormatNumber(float64(k) / 100)
		}
	}
	return FormatNumber(float64((a*1000*2+255)/(255*2)) / 1000) // round(a / 0.255)
}

// colorNumber formats a color component like browsers: six significant
// digits, exponent digits unpadded.
func colorNumber(v float64) string {
	if v == 0 {
		return "0"
	}
	s := strconv.FormatFloat(v, 'g', 6, 64)
	if i := strings.IndexByte(s, 'e'); i >= 0 && i+2 < len(s) && s[i+2] == '0' {
		s = s[:i+2] + strings.TrimLeft(s[i+2:len(s)-1], "0") + s[len(s)-1:]
	}
	return s
}

// ErrColor reports a value that is not a valid color.
var ErrColor = errors.New("css: invalid color")

// colorKind tells the kinds of [ColorValue] apart.
type colorKind uint8

const (
	colorAbsolute colorKind = iota
	colorCurrent
	colorSystem
	colorLightDark
	colorMix
	colorRelative
	colorContrast
)

// A ColorValue is a parsed <color>, which may depend on its context:
// currentcolor, system colors, light-dark(), and color-mix(), relative
// colors and contrast-color() over those. Resolve computes the color.
type ColorValue struct {
	kind  colorKind
	color Color // colorAbsolute
	name  string
	args  []*ColorValue

	// color-mix()
	mixSpace ColorSpace
	hue      HueInterpolation
	pct      [2]float64 // NaN when omitted
	pctText  [2]string

	// relative colors
	fn       string // rgb, hsl, hwb, lab, lch, oklab, oklch, color, alpha
	relSpace ColorSpace
	channels [4][]Value // nil alpha means the alpha keyword
}

// HueInterpolation is a hue interpolation method of color-mix() and
// gradients (CSS Color 4, 12.4).
type HueInterpolation uint8

// Hue interpolation methods.
const (
	ShorterHue HueInterpolation = iota
	LongerHue
	IncreasingHue
	DecreasingHue
)

var hueNames = [...]string{"shorter", "longer", "increasing", "decreasing"}

// String returns the CSS keyword, such as "shorter".
func (h HueInterpolation) String() string { return hueNames[h] }

// A ColorContext supplies what a [ColorValue] may depend on.
type ColorContext struct {
	// CurrentColor is the used value of the 'color' property, for
	// currentcolor. The zero Color is transparent black, so set it.
	CurrentColor Color
	// Dark selects the second color of light-dark().
	Dark bool
	// System, if set, overrides the built-in system color palette
	// (names are lowercase).
	System func(name string) (Color, bool)
}

// ParseColorString parses a <color> from text.
func ParseColorString(s string) (*ColorValue, error) {
	v, err := ParseComponentValue(s)
	if err != nil {
		return nil, ErrColor
	}
	return ParseColor(v)
}

// ParseColor parses one component value as a <color>: hex colors,
// named and system colors, transparent, currentcolor, rgb(), rgba(),
// hsl(), hsla(), hwb(), lab(), lch(), oklab(), oklch(), color() with
// every predefined space, color-mix(), light-dark(), contrast-color(),
// and the relative color syntax ("rgb(from red r g calc(b + 20))").
// Math functions may appear in components.
func ParseColor(v Value) (*ColorValue, error) {
	cv, ok := parseColor(v, 0)
	if !ok {
		return nil, ErrColor
	}
	return cv, nil
}

const maxColorDepth = 32

func parseColor(v Value, depth int) (*ColorValue, bool) {
	if depth > maxColorDepth {
		return nil, false
	}
	switch v.Type {
	case Hash:
		c, ok := parseHex(v.Value)
		return &ColorValue{color: c}, ok
	case Ident:
		name := strings.ToLower(v.Value)
		if !isASCIIName(v.Value) {
			return nil, false
		}
		switch name {
		case "transparent":
			c := Transparent
			c.name = name
			return &ColorValue{color: c}, true
		case "currentcolor":
			return &ColorValue{kind: colorCurrent, name: name}, true
		}
		if rgb, ok := colorspace.Named(name); ok {
			c := RGB8(uint8(math.Round(rgb.R*255)), uint8(math.Round(rgb.G*255)), uint8(math.Round(rgb.B*255)), 255)
			c.name = name
			return &ColorValue{color: c}, true
		}
		if _, ok := systemColors[name]; ok {
			return &ColorValue{kind: colorSystem, name: name}, true
		}
		return nil, false
	case Function:
		return parseColorFunction(v, depth)
	}
	return nil, false
}

func parseHex(h string) (Color, bool) {
	var d [8]uint8
	if len(h) != 3 && len(h) != 4 && len(h) != 6 && len(h) != 8 {
		return Color{}, false
	}
	for i := 0; i < len(h); i++ {
		c := rune(h[i])
		if !isHex(c) {
			return Color{}, false
		}
		d[i] = uint8(hexVal(c))
	}
	switch len(h) {
	case 3:
		return RGB8(d[0]*17, d[1]*17, d[2]*17, 255), true
	case 4:
		return RGB8(d[0]*17, d[1]*17, d[2]*17, d[3]*17), true
	case 6:
		return RGB8(d[0]<<4|d[1], d[2]<<4|d[3], d[4]<<4|d[5], 255), true
	}
	return RGB8(d[0]<<4|d[1], d[2]<<4|d[3], d[4]<<4|d[5], d[6]<<4|d[7]), true
}

// colorArgs is the split argument list of a color function.
type colorArgs struct {
	comps  []Value
	alpha  *Value
	legacy bool
}

func splitColorArgs(children []Value) (colorArgs, bool) {
	var a colorArgs
	if hasTopLevelComma(children) {
		a.legacy = true
		for _, g := range SplitCommas(children) {
			g = TrimWhitespace(g)
			if len(g) != 1 {
				return a, false
			}
			a.comps = append(a.comps, g[0])
		}
		if len(a.comps) == 4 {
			a.alpha = &a.comps[3]
			a.comps = a.comps[:3]
		}
		return a, len(a.comps) == 3
	}
	var vals []Value
	for _, v := range children {
		if v.Type != Whitespace {
			vals = append(vals, v)
		}
	}
	for i, v := range vals {
		if v.IsDelim('/') {
			if i != len(vals)-2 {
				return a, false
			}
			a.alpha = &vals[i+1]
			vals = vals[:i]
			break
		}
	}
	a.comps = vals
	return a, true
}

func hasTopLevelComma(vs []Value) bool {
	for _, v := range vs {
		if v.Type == Comma {
			return true
		}
	}
	return false
}

// compKind says which value types a component accepts.
type compKind uint8

const (
	compNumber compKind = 1 << iota
	compPercent
	compAngle
	compNone
)

// component evaluates one color component. pctRef is what 100% means.
// The second result reports a missing component ("none"), the third
// success. Percentages and numbers are reported in the same scale.
func component(v Value, kinds compKind, pctRef float64, env *MathEnv) (float64, compKind, bool) {
	switch v.Type {
	case Number:
		if kinds&compNumber != 0 {
			return v.Num, compNumber, true
		}
	case Percentage:
		if kinds&compPercent != 0 {
			return v.Num / 100 * pctRef, compPercent, true
		}
	case Dimension:
		if kinds&compAngle != 0 && KindOf(v.Unit) == AngleUnit {
			q, _ := Quantity{v.Num, strings.ToLower(v.Unit)}.Canonical()
			return q.Value, compAngle, true
		}
	case Ident:
		name := strings.ToLower(v.Value)
		if name == "none" && kinds&compNone != 0 {
			return math.NaN(), compNone, true
		}
		if env != nil {
			if q, ok := env.Vars[name]; ok && q.Unit == "" {
				if kinds&compNumber == 0 && kinds&compAngle == 0 {
					return 0, 0, false
				}
				return q.Value, compNumber, true
			}
		}
	case Function:
		if !IsMathFunction(v) {
			return 0, 0, false
		}
		m, err := ParseMath(v)
		if err != nil {
			return 0, 0, false
		}
		e := MathEnv{}
		if env != nil {
			e = *env
		}
		e.Percent = nil
		q, err := m.Eval(&e)
		if err != nil {
			return 0, 0, false
		}
		if math.IsNaN(q.Value) {
			// A math result of NaN is censored to 0 (CSS Values 4); a
			// NaN component would mean "none".
			q.Value = 0
		}
		switch q.Unit {
		case "":
			if kinds&compNumber != 0 {
				return q.Value, compNumber, true
			}
		case "%":
			if kinds&compPercent != 0 {
				return q.Value / 100 * pctRef, compPercent, true
			}
		case "deg":
			if kinds&compAngle != 0 {
				return q.Value, compAngle, true
			}
		}
	}
	return 0, 0, false
}

func normalizeHue(h float64) float64 {
	if math.IsNaN(h) || math.IsInf(h, 0) {
		if math.IsNaN(h) {
			return h
		}
		return 0
	}
	h = math.Mod(h, 360)
	if h < 0 {
		h += 360
	}
	return h
}

func clamp(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
		return v
	}
	return math.Max(lo, math.Min(hi, v))
}

// parseAlpha evaluates an alpha component; a nil value means opaque.
func parseAlpha(v *Value, modern bool, env *MathEnv) (float64, bool) {
	if v == nil {
		return 1, true
	}
	kinds := compNumber | compPercent
	if modern {
		kinds |= compNone
	}
	a, _, ok := component(*v, kinds, 1, env)
	if !ok {
		return 0, false
	}
	if math.IsNaN(a) {
		return a, true
	}
	return clamp(a, 0, 1), true
}

func parseColorFunction(v Value, depth int) (*ColorValue, bool) {
	name := strings.ToLower(v.Value)
	if !isASCIIName(v.Value) {
		return nil, false
	}
	switch name {
	case "color-mix":
		return parseColorMix(v, depth)
	case "light-dark":
		args := SplitCommas(v.Children)
		if len(args) != 2 {
			return nil, false
		}
		cv := &ColorValue{kind: colorLightDark}
		for _, a := range args {
			a = TrimWhitespace(a)
			if len(a) != 1 {
				return nil, false
			}
			c, ok := parseColor(a[0], depth+1)
			if !ok {
				return nil, false
			}
			cv.args = append(cv.args, c)
		}
		return cv, true
	case "contrast-color":
		a := TrimWhitespace(v.Children)
		if len(a) != 1 {
			return nil, false
		}
		c, ok := parseColor(a[0], depth+1)
		if !ok {
			return nil, false
		}
		return &ColorValue{kind: colorContrast, args: []*ColorValue{c}}, true
	}
	switch name {
	case "rgba":
		name = "rgb"
	case "hsla":
		name = "hsl"
	}
	// Relative color syntax.
	if ch := TrimWhitespace(v.Children); len(ch) > 0 && ch[0].IsIdent("from") {
		return parseRelativeColor(name, ch[1:], depth)
	}
	args, ok := splitColorArgs(v.Children)
	if !ok {
		return nil, false
	}
	c, ok := absoluteColor(name, args, nil)
	if !ok {
		return nil, false
	}
	return &ColorValue{color: c}, true
}

// absoluteColor computes the color of a color function from its split
// arguments; env supplies channel keywords in relative colors.
func absoluteColor(name string, a colorArgs, env *MathEnv) (Color, bool) {
	modern := !a.legacy
	switch name {
	case "rgb":
		if len(a.comps) != 3 {
			return Color{}, false
		}
		kinds := compNumber | compPercent
		if modern {
			kinds |= compNone
		}
		var ch [3]float64
		var first compKind
		missing := false
		for i, v := range a.comps {
			x, k, ok := component(v, kinds, 255, env)
			if !ok {
				return Color{}, false
			}
			if a.legacy {
				if i == 0 {
					first = k
				} else if k != first {
					return Color{}, false
				}
			}
			if k == compNone {
				missing = true
			}
			ch[i] = x
		}
		alpha, ok := parseAlpha(a.alpha, modern, env)
		if !ok {
			return Color{}, false
		}
		if missing || math.IsNaN(alpha) || env != nil {
			c := Color{Space: SRGB, Alpha: alpha}
			for i, x := range ch {
				if env != nil {
					c.C[i] = x / 255
				} else {
					c.C[i] = clamp(x, 0, 255) / 255
				}
			}
			return c, true
		}
		return legacyRGB(ch[0], ch[1], ch[2], alpha), true
	case "hsl", "hwb":
		if len(a.comps) != 3 || (a.legacy && name == "hwb") {
			return Color{}, false
		}
		h, _, ok := component(a.comps[0], compNumber|compAngle|noneIf(modern), 0, env)
		if !ok {
			return Color{}, false
		}
		kinds := compPercent
		if modern {
			kinds |= compNumber | compNone
		}
		s, _, ok1 := component(a.comps[1], kinds, 100, env)
		l, _, ok2 := component(a.comps[2], kinds, 100, env)
		alpha, ok3 := parseAlpha(a.alpha, modern, env)
		if !ok1 || !ok2 || !ok3 {
			return Color{}, false
		}
		space := HSL
		if name == "hwb" {
			space = HWB
		}
		if name == "hsl" && env == nil {
			s, l = clamp(s, 0, math.Inf(1)), clamp(l, 0, 100)
			if a.comps[1].Type == Percentage {
				// Chrome clamps a percentage saturation to 100% (a plain
				// number is left alone).
				s = math.Min(s, 100)
			}
		}
		c := Color{Space: space, C: [3]float64{normalizeHue(h), s, l}, Alpha: alpha}
		if env != nil {
			// Relative hsl() and hwb() give a full-precision sRGB color.
			return c.Convert(SRGB), true
		}
		if math.IsNaN(h) || math.IsNaN(s) || math.IsNaN(l) || math.IsNaN(alpha) {
			return c, true
		}
		rgb := c.Convert(SRGB)
		return legacyRGB(rgb.C[0]*255, rgb.C[1]*255, rgb.C[2]*255, alpha), true
	case "lab", "lch", "oklab", "oklch":
		if a.legacy || len(a.comps) != 3 {
			return Color{}, false
		}
		space, _ := ParseColorSpace(name)
		lRef, abRef, cRef := 100.0, 125.0, 150.0
		if space == OKLab || space == OKLCH {
			lRef, abRef, cRef = 1, 0.4, 0.4
		}
		all := compNumber | compPercent | compNone
		l, _, ok1 := component(a.comps[0], all, lRef, env)
		var c1, c2 float64
		var ok2, ok3 bool
		if space == Lab || space == OKLab {
			c1, _, ok2 = component(a.comps[1], all, abRef, env)
			c2, _, ok3 = component(a.comps[2], all, abRef, env)
		} else {
			c1, _, ok2 = component(a.comps[1], all, cRef, env)
			c2, _, ok3 = component(a.comps[2], compNumber|compAngle|compNone, 0, env)
			c1 = clamp(c1, 0, math.Inf(1))
			c2 = normalizeHue(c2)
		}
		alpha, ok4 := parseAlpha(a.alpha, true, env)
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return Color{}, false
		}
		l = clamp(l, 0, lRef)
		return Color{Space: space, C: [3]float64{l, c1, c2}, Alpha: alpha}, true
	case "color":
		if a.legacy || len(a.comps) != 4 || a.comps[0].Type != Ident {
			return Color{}, false
		}
		space, ok := ParseColorSpace(a.comps[0].Value)
		if !ok || !space.predefined() {
			return Color{}, false
		}
		c := Color{Space: space}
		for i, v := range a.comps[1:] {
			x, _, ok := component(v, compNumber|compPercent|compNone, 1, env)
			if !ok {
				return Color{}, false
			}
			c.C[i] = x
		}
		alpha, ok := parseAlpha(a.alpha, true, env)
		if !ok {
			return Color{}, false
		}
		c.Alpha = alpha
		return c, true
	}
	return Color{}, false
}

func noneIf(b bool) compKind {
	if b {
		return compNone
	}
	return 0
}

// Absolute returns the color when it needs no context.
func (cv *ColorValue) Absolute() (Color, bool) {
	switch cv.kind {
	case colorAbsolute:
		c := cv.color
		c.name = ""
		return c, true
	case colorMix, colorRelative, colorContrast, colorLightDark:
		for _, a := range cv.args {
			if _, ok := a.Absolute(); !ok {
				return Color{}, false
			}
		}
		if cv.kind == colorLightDark {
			return Color{}, false
		}
		return cv.Resolve(nil), true
	}
	return Color{}, false
}

// Resolve computes the color in a context (nil means currentcolor is
// black, the light color scheme and the default system colors).
func (cv *ColorValue) Resolve(ctx *ColorContext) Color {
	if ctx == nil {
		ctx = &ColorContext{CurrentColor: RGB8(0, 0, 0, 255)}
	}
	switch cv.kind {
	case colorAbsolute:
		c := cv.color
		c.name = ""
		return c
	case colorCurrent:
		return ctx.CurrentColor
	case colorSystem:
		if ctx.System != nil {
			if c, ok := ctx.System(cv.name); ok {
				return c
			}
		}
		return SystemColor(cv.name, ctx.Dark)
	case colorLightDark:
		if ctx.Dark {
			return cv.args[1].Resolve(ctx)
		}
		return cv.args[0].Resolve(ctx)
	case colorContrast:
		return contrastColor(cv.args[0].Resolve(ctx))
	case colorMix:
		return cv.resolveMix(ctx)
	case colorRelative:
		return cv.resolveRelative(ctx)
	}
	return Color{}
}

// String serializes the color as specified (CSS Color 4, 15): named
// and system colors keep their keyword, functions that depend on
// context keep their form, and everything else serializes as its
// computed color.
func (cv *ColorValue) String() string {
	switch cv.kind {
	case colorAbsolute:
		if cv.color.name != "" {
			return cv.color.name
		}
		return cv.color.String()
	case colorCurrent, colorSystem:
		return cv.name
	case colorLightDark:
		return "light-dark(" + cv.args[0].String() + ", " + cv.args[1].String() + ")"
	case colorContrast:
		return "contrast-color(" + cv.args[0].String() + ")"
	case colorMix:
		return cv.mixString()
	case colorRelative:
		return cv.relativeString()
	}
	return ""
}

// contrastColor picks white or black, whichever contrasts more with c
// (WCAG 2 contrast ratio), as contrast-color() does.
func contrastColor(c Color) Color {
	r, g, b, _ := c.SRGB()
	lum := 0.2126*linSRGB(r) + 0.7152*linSRGB(g) + 0.0722*linSRGB(b)
	white := 1.05 / (lum + 0.05)
	black := (lum + 0.05) / 0.05
	if white > black {
		return RGB8(255, 255, 255, 255)
	}
	return RGB8(0, 0, 0, 255)
}
