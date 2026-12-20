package css

import (
	"math"
	"strings"
)

// systemColors maps each system color (CSS Color 4, 6.2) and deprecated
// system color to its light and dark values, as Chrome renders them.
var systemColors = map[string][2]Color{}

func init() {
	base := map[string][2][4]uint8{
		"canvas":           {{255, 255, 255, 255}, {18, 18, 18, 255}},
		"canvastext":       {{0, 0, 0, 255}, {255, 255, 255, 255}},
		"linktext":         {{0, 0, 238, 255}, {158, 158, 255, 255}},
		"visitedtext":      {{85, 26, 139, 255}, {208, 173, 240, 255}},
		"activetext":       {{255, 0, 0, 255}, {255, 0, 0, 255}},
		"buttonface":       {{239, 239, 239, 255}, {107, 107, 107, 255}},
		"buttontext":       {{0, 0, 0, 255}, {255, 255, 255, 255}},
		"buttonborder":     {{0, 0, 0, 255}, {255, 255, 255, 255}},
		"field":            {{255, 255, 255, 255}, {59, 59, 59, 255}},
		"fieldtext":        {{0, 0, 0, 255}, {255, 255, 255, 255}},
		"highlight":        {{0, 65, 198, 204}, {0, 65, 198, 204}},
		"highlighttext":    {{255, 255, 255, 255}, {255, 255, 255, 255}},
		"selecteditem":     {{25, 103, 210, 255}, {153, 200, 255, 255}},
		"selecteditemtext": {{255, 255, 255, 255}, {59, 59, 59, 255}},
		"mark":             {{255, 255, 0, 255}, {255, 255, 0, 255}},
		"marktext":         {{0, 0, 0, 255}, {0, 0, 0, 255}},
		"graytext":         {{128, 128, 128, 255}, {128, 128, 128, 255}},
		"accentcolor":      {{0, 117, 255, 255}, {0, 117, 255, 255}},
		"accentcolortext":  {{255, 255, 255, 255}, {255, 255, 255, 255}},
	}
	for name, v := range base {
		systemColors[name] = [2]Color{RGB8(v[0][0], v[0][1], v[0][2], v[0][3]), RGB8(v[1][0], v[1][1], v[1][2], v[1][3])}
	}
	for old, cur := range map[string]string{
		"activeborder": "buttonborder", "activecaption": "canvas", "appworkspace": "canvas",
		"background": "canvas", "buttonhighlight": "buttonface", "buttonshadow": "buttonface",
		"captiontext": "canvastext", "inactiveborder": "buttonborder", "inactivecaption": "canvas",
		"inactivecaptiontext": "graytext", "infobackground": "canvas", "infotext": "canvastext",
		"menu": "canvas", "menutext": "canvastext", "scrollbar": "canvas",
		"threeddarkshadow": "buttonborder", "threedface": "buttonface", "threedhighlight": "buttonborder",
		"threedlightshadow": "buttonborder", "threedshadow": "buttonborder", "window": "canvas",
		"windowframe": "buttonborder", "windowtext": "canvastext",
	} {
		systemColors[old] = systemColors[cur]
	}
}

// SystemColor returns the built-in value of a system color such as
// "canvas" or "buttontext" (lowercase) for the light or dark color
// scheme. Unknown names give transparent black.
func SystemColor(name string, dark bool) Color {
	v, ok := systemColors[name]
	if !ok {
		return Transparent
	}
	if dark {
		return v[1]
	}
	return v[0]
}

// parseColorMix parses color-mix([in <space> [<hue> hue]]?, <color>
// <percentage>?, <color> <percentage>?). The interpolation space
// defaults to oklab.
func parseColorMix(v Value, depth int) (*ColorValue, bool) {
	args := SplitCommas(v.Children)
	cv := &ColorValue{kind: colorMix, mixSpace: OKLab, pct: [2]float64{math.NaN(), math.NaN()}}
	if len(args) == 3 {
		head := nonWhitespace(args[0])
		if len(head) < 2 || !head[0].IsIdent("in") || head[1].Type != Ident {
			return nil, false
		}
		space, ok := ParseColorSpace(head[1].Value)
		if !ok {
			return nil, false
		}
		cv.mixSpace = space
		switch len(head) {
		case 2:
		case 4:
			if space.hueIndex() < 0 || head[2].Type != Ident || !head[3].IsIdent("hue") {
				return nil, false
			}
			found := false
			for i, n := range hueNames {
				if head[2].IsIdent(n) {
					cv.hue, found = HueInterpolation(i), true
				}
			}
			if !found {
				return nil, false
			}
		default:
			return nil, false
		}
		args = args[1:]
	}
	if len(args) != 2 {
		return nil, false
	}
	for i, a := range args {
		vals := nonWhitespace(a)
		if len(vals) == 0 || len(vals) > 2 {
			return nil, false
		}
		var colorVal, pctVal *Value
		for j := range vals {
			if isPercentValue(vals[j]) {
				if pctVal != nil {
					return nil, false
				}
				pctVal = &vals[j]
			} else {
				if colorVal != nil {
					return nil, false
				}
				colorVal = &vals[j]
			}
		}
		if colorVal == nil {
			return nil, false
		}
		c, ok := parseColor(*colorVal, depth+1)
		if !ok {
			return nil, false
		}
		cv.args = append(cv.args, c)
		if pctVal != nil {
			p, _, ok := component(*pctVal, compPercent, 100, nil)
			if !ok || p < 0 || p > 100 {
				return nil, false
			}
			cv.pct[i] = p
			if pctVal.Type == Function {
				cv.pctText[i] = "calc(" + FormatNumber(p) + "%)"
			} else {
				cv.pctText[i] = FormatNumber(p) + "%"
			}
		}
	}
	// Browsers print the complement of a single plain percentage, and
	// drop an even 50/50 split.
	switch {
	case cv.pctText[0] != "" && cv.pctText[1] == "" && !strings.HasPrefix(cv.pctText[0], "calc"):
		cv.pctText[1] = FormatNumber(100-cv.pct[0]) + "%"
	case cv.pctText[1] != "" && cv.pctText[0] == "" && !strings.HasPrefix(cv.pctText[1], "calc"):
		cv.pctText[0] = FormatNumber(100-cv.pct[1]) + "%"
	}
	if cv.pctText[0] == "50%" && cv.pctText[1] == "50%" {
		cv.pctText = [2]string{}
	}
	return cv, true
}

func isPercentValue(v Value) bool {
	if v.Type == Percentage {
		return true
	}
	if IsMathFunction(v) {
		m, err := ParseMath(v)
		if err != nil {
			return false
		}
		q, err := m.Eval(nil)
		return err == nil && q.Unit == "%"
	}
	return false
}

func nonWhitespace(vs []Value) []Value {
	var out []Value
	for _, v := range vs {
		if v.Type != Whitespace {
			out = append(out, v)
		}
	}
	return out
}

func (cv *ColorValue) mixString() string {
	var b strings.Builder
	b.WriteString("color-mix(")
	if cv.mixSpace != OKLab || cv.hue != ShorterHue {
		b.WriteString("in ")
		b.WriteString(cv.mixSpace.String())
		if cv.hue != ShorterHue {
			b.WriteByte(' ')
			b.WriteString(cv.hue.String())
			b.WriteString(" hue")
		}
		b.WriteString(", ")
	}
	for i, a := range cv.args {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(a.String())
		if cv.pctText[i] != "" {
			b.WriteByte(' ')
			b.WriteString(cv.pctText[i])
		}
	}
	b.WriteByte(')')
	return b.String()
}

func (cv *ColorValue) resolveMix(ctx *ColorContext) Color {
	p1, p2 := cv.pct[0], cv.pct[1]
	switch {
	case math.IsNaN(p1) && math.IsNaN(p2):
		p1, p2 = 50, 50
	case math.IsNaN(p1):
		p1 = 100 - p2
	case math.IsNaN(p2):
		p2 = 100 - p1
	}
	sum := p1 + p2
	mult := 1.0
	if sum < 100 {
		mult = sum / 100
	}
	if sum == 0 {
		p1, p2, sum = 50, 50, 100
	}
	a, b := cv.args[0].Resolve(ctx), cv.args[1].Resolve(ctx)
	c := Mix(a, b, p2/sum, cv.mixSpace, cv.hue)
	if !math.IsNaN(c.Alpha) {
		c.Alpha *= mult
	}
	return c
}

// analog lists the analogous-component category of each component of
// each space (CSS Color 4, 12.2): 1 red, 2 green, 3 blue, 4 lightness,
// 5 colorfulness, 6 hue, 7 opponent a, 8 opponent b; 0 none.
func analog(s ColorSpace) [3]uint8 {
	switch s {
	case Lab, OKLab:
		return [3]uint8{4, 7, 8}
	case LCH, OKLCH:
		return [3]uint8{4, 5, 6}
	case HSL:
		return [3]uint8{6, 5, 4}
	case HWB:
		return [3]uint8{6, 0, 0}
	}
	return [3]uint8{1, 2, 3}
}

// toInterpolationSpace converts c for interpolation, carrying missing
// components over to analogous components of the destination.
func toInterpolationSpace(c Color, space ColorSpace) Color {
	out := c.Convert(space)
	if c.Space == space && !c.legacy {
		return out
	}
	src, dst := analog(c.Space), analog(space)
	for i := range src {
		if !math.IsNaN(c.C[i]) || src[i] == 0 {
			continue
		}
		for j := range dst {
			if dst[j] == src[i] {
				out.C[j] = math.NaN()
			}
		}
	}
	return out
}

// Mix interpolates between colors a and b in a color space (CSS Color
// 4, 12): t is the fraction of b, from 0 to 1. Missing components take
// the other color's value, alpha is premultiplied, and hue follows the
// given method. HSL and HWB results come back as sRGB, since those are
// forms of it; legacy-ness is not kept.
func Mix(a, b Color, t float64, space ColorSpace, hue HueInterpolation) Color {
	x, y := toInterpolationSpace(a, space), toInterpolationSpace(b, space)
	hi := space.hueIndex()
	for i := 0; i < 3; i++ {
		switch {
		case math.IsNaN(x.C[i]) && !math.IsNaN(y.C[i]):
			x.C[i] = y.C[i]
		case math.IsNaN(y.C[i]) && !math.IsNaN(x.C[i]):
			y.C[i] = x.C[i]
		}
	}
	switch {
	case math.IsNaN(x.Alpha) && !math.IsNaN(y.Alpha):
		x.Alpha = y.Alpha
	case math.IsNaN(y.Alpha) && !math.IsNaN(x.Alpha):
		y.Alpha = x.Alpha
	}
	ax, ay := x.Alpha, y.Alpha
	if math.IsNaN(ax) {
		ax, ay = 1, 1
	}
	for i := 0; i < 3; i++ {
		if i != hi {
			x.C[i] *= ax
			y.C[i] *= ay
		}
	}
	if hi >= 0 && !math.IsNaN(x.C[hi]) {
		h1, h2 := x.C[hi], y.C[hi]
		d := h2 - h1
		switch hue {
		case ShorterHue:
			if d > 180 {
				h1 += 360
			} else if d < -180 {
				h2 += 360
			}
		case LongerHue:
			if 0 < d && d < 180 {
				h1 += 360
			} else if -180 < d && d <= 0 {
				h2 += 360
			}
		case IncreasingHue:
			if d < 0 {
				h2 += 360
			}
		case DecreasingHue:
			if d > 0 {
				h1 += 360
			}
		}
		x.C[hi], y.C[hi] = h1, h2
	}
	out := Color{Space: space}
	for i := 0; i < 3; i++ {
		out.C[i] = x.C[i] + (y.C[i]-x.C[i])*t
	}
	alpha := ax + (ay-ax)*t
	if math.IsNaN(x.Alpha) {
		out.Alpha = math.NaN()
	} else {
		out.Alpha = alpha
	}
	for i := 0; i < 3; i++ {
		if i != hi && alpha != 0 {
			out.C[i] /= alpha
		}
	}
	if hi >= 0 {
		out.C[hi] = normalizeHue(out.C[hi])
	}
	if (space == HSL || space == HWB) && !math.IsNaN(out.C[0]) && !math.IsNaN(out.C[1]) && !math.IsNaN(out.C[2]) {
		out = out.Convert(SRGB)
	}
	return out
}

// relativeSpaces gives the space and channel keywords of each relative
// color function.
func relativeChannels(fn string, space ColorSpace) []string {
	switch fn {
	case "rgb":
		return []string{"r", "g", "b"}
	case "hsl":
		return []string{"h", "s", "l"}
	case "hwb":
		return []string{"h", "w", "b"}
	case "lab", "oklab":
		return []string{"l", "a", "b"}
	case "lch", "oklch":
		return []string{"l", "c", "h"}
	case "color":
		if space == XYZD50 || space == XYZD65 {
			return []string{"x", "y", "z"}
		}
		return []string{"r", "g", "b"}
	}
	return nil
}

func parseRelativeColor(fn string, vs []Value, depth int) (*ColorValue, bool) {
	vals := nonWhitespace(vs)
	if len(vals) == 0 {
		return nil, false
	}
	origin, ok := parseColor(vals[0], depth+1)
	if !ok {
		return nil, false
	}
	cv := &ColorValue{kind: colorRelative, fn: fn, args: []*ColorValue{origin}}
	rest := vals[1:]
	switch fn {
	case "rgb", "hsl", "hwb", "lab", "lch", "oklab", "oklch":
		cv.relSpace, _ = ParseColorSpace(fn)
		if fn == "rgb" {
			cv.relSpace = SRGB
		}
	case "color":
		if len(rest) == 0 || rest[0].Type != Ident {
			return nil, false
		}
		space, ok := ParseColorSpace(rest[0].Value)
		if !ok || !space.predefined() {
			return nil, false
		}
		cv.relSpace = space
		rest = rest[1:]
	case "alpha":
		// alpha(from <color> [/ <alpha>]?)
		switch {
		case len(rest) == 0:
		case len(rest) == 2 && rest[0].IsDelim('/'):
			cv.channels[3] = rest[1:2]
		default:
			return nil, false
		}
		return cv, cv.checkRelative()
	default:
		return nil, false
	}
	if len(rest) != 3 && !(len(rest) == 5 && rest[3].IsDelim('/')) {
		return nil, false
	}
	for i := 0; i < 3; i++ {
		cv.channels[i] = rest[i : i+1]
	}
	if len(rest) == 5 {
		cv.channels[3] = rest[4:5]
	}
	return cv, cv.checkRelative()
}

// checkRelative validates channel expressions by resolving against a
// dummy origin: any keyword the function allows is defined.
func (cv *ColorValue) checkRelative() bool {
	_, ok := cv.relativeWith(Color{Space: cv.relSpace, Alpha: 1})
	return ok
}

func (cv *ColorValue) resolveRelative(ctx *ColorContext) Color {
	c, _ := cv.relativeWith(cv.args[0].Resolve(ctx))
	return c
}

func (cv *ColorValue) relativeWith(origin Color) (Color, bool) {
	if cv.fn == "alpha" {
		out := origin
		out.legacy, out.name = false, ""
		if cv.channels[3] != nil {
			env := &MathEnv{Vars: map[string]Quantity{"alpha": {nanZero(origin.Alpha), ""}}}
			a, ok := parseAlpha(&cv.channels[3][0], true, env)
			if !ok {
				return Color{}, false
			}
			out.Alpha = a
		}
		return out, true
	}
	space := cv.relSpace
	conv := origin.Convert(space)
	sameSpace := origin.Space == space && !origin.legacy
	names := relativeChannels(cv.fn, space)
	vars := map[string]Quantity{"alpha": {nanZero(origin.Alpha), ""}}
	scale := 1.0
	if cv.fn == "rgb" {
		scale = 255
	}
	for i, n := range names {
		vars[n] = Quantity{nanZero(conv.C[i]) * scale, ""}
	}
	env := &MathEnv{Vars: vars}
	var args colorArgs
	if cv.fn == "color" {
		args.comps = append(args.comps, Value{Token: Token{Type: Ident, Value: space.String()}})
	}
	for i := 0; i < 3; i++ {
		args.comps = append(args.comps, cv.channels[i][0])
	}
	alphaVal := Value{Token: Token{Type: Ident, Value: "alpha"}}
	if cv.channels[3] != nil {
		alphaVal = cv.channels[3][0]
	}
	args.alpha = &alphaVal
	out, ok := absoluteColor(cv.fn, args, env)
	if !ok {
		return Color{}, false
	}
	// A bare channel keyword copies a missing component of an origin in
	// the same space.
	if sameSpace {
		for i, n := range names {
			if v := cv.channels[i][0]; v.Type == Ident && strings.EqualFold(v.Value, n) && math.IsNaN(origin.C[i]) {
				out.C[i] = math.NaN()
			}
		}
	}
	if v := alphaVal; v.Type == Ident && strings.EqualFold(v.Value, "alpha") && math.IsNaN(origin.Alpha) {
		out.Alpha = math.NaN()
	}
	return out, true
}

func nanZero(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	return v
}

func (cv *ColorValue) relativeString() string {
	var b strings.Builder
	b.WriteString(cv.fn)
	b.WriteString("(from ")
	b.WriteString(cv.args[0].String())
	if cv.fn == "color" {
		b.WriteByte(' ')
		b.WriteString(cv.relSpace.String())
	}
	if cv.fn != "alpha" {
		for i := 0; i < 3; i++ {
			b.WriteByte(' ')
			b.WriteString(serializeChannel(cv.channels[i][0]))
		}
	}
	if cv.channels[3] != nil {
		b.WriteString(" / ")
		b.WriteString(serializeChannel(cv.channels[3][0]))
	}
	b.WriteByte(')')
	return b.String()
}

// serializeChannel writes a relative color channel: keywords in
// lowercase, numbers in canonical form, math functions simplified.
func serializeChannel(v Value) string {
	switch v.Type {
	case Ident:
		return strings.ToLower(v.Value)
	case Number:
		return FormatNumber(v.Num)
	case Percentage:
		return FormatNumber(v.Num) + "%"
	case Dimension:
		return FormatNumber(v.Num) + strings.ToLower(v.Unit)
	case Function:
		if m, err := ParseMath(v); err == nil {
			return m.Serialize()
		}
	}
	return v.String()
}
