package colorspace

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// ErrSyntax is returned by Parse for text that is not a CSS colour it
// knows.
var ErrSyntax = errors.New("colorspace: invalid CSS colour")

// ErrCurrentColor is returned by Parse for "currentcolor", whose value
// depends on where it is used.
var ErrCurrentColor = errors.New("colorspace: currentcolor has no value of its own")

// Parse reads a CSS colour: #rgb, #rgba, #rrggbb, #rrggbbaa, a named
// colour or "transparent", or one of the functions rgb(), rgba(), hsl(),
// hsla(), hwb(), lab(), lch(), oklab() and oklch(), in the modern
// space-separated syntax (with "none" and "/ alpha") or the legacy
// comma-separated one. Keywords are case-insensitive. Colours outside
// sRGB are returned unclipped; call Clip or NRGBA to bring them in.
// color() and relative colour syntax are not supported.
func Parse(s string) (RGB, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "#") {
		return parseHex(s[1:])
	}
	low := strings.ToLower(s)
	open := strings.IndexByte(low, '(')
	if open < 0 {
		if low == "currentcolor" {
			return RGB{}, ErrCurrentColor
		}
		if low == "transparent" {
			return RGB{}, nil
		}
		if v, ok := named[low]; ok {
			return RGB{float64(v>>16) / 255, float64(v>>8&0xff) / 255, float64(v&0xff) / 255, 1}, nil
		}
		return RGB{}, fmt.Errorf("%w: %q", ErrSyntax, s)
	}
	if !strings.HasSuffix(low, ")") {
		return RGB{}, fmt.Errorf("%w: %q", ErrSyntax, s)
	}
	name := strings.TrimSpace(low[:open])
	args, legacy, err := splitArgs(low[open+1 : len(low)-1])
	if err != nil {
		return RGB{}, fmt.Errorf("%w: %q", ErrSyntax, s)
	}
	c, ok := parseFunc(name, args, legacy)
	if !ok {
		return RGB{}, fmt.Errorf("%w: %q", ErrSyntax, s)
	}
	return c, nil
}

// MustParse is Parse that panics on error, for colour constants.
func MustParse(s string) RGB {
	c, err := Parse(s)
	if err != nil {
		panic(err)
	}
	return c
}

func parseHex(h string) (RGB, error) {
	for i := 0; i < len(h); i++ {
		// Test digits before folding case: c|0x20 maps the control
		// bytes 0x10-0x19 onto '0'-'9' (#271).
		c := h[i]
		if !(c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'f') {
			return RGB{}, fmt.Errorf("%w: #%s", ErrSyntax, h)
		}
	}
	v, err := strconv.ParseUint(h, 16, 64)
	if err != nil {
		return RGB{}, fmt.Errorf("%w: #%s", ErrSyntax, h)
	}
	var r, g, b, a uint64
	switch len(h) {
	case 3:
		r, g, b, a = (v>>8&0xf)*17, (v>>4&0xf)*17, (v&0xf)*17, 255
	case 4:
		r, g, b, a = (v>>12&0xf)*17, (v>>8&0xf)*17, (v>>4&0xf)*17, (v&0xf)*17
	case 6:
		r, g, b, a = v>>16&0xff, v>>8&0xff, v&0xff, 255
	case 8:
		r, g, b, a = v>>24&0xff, v>>16&0xff, v>>8&0xff, v&0xff
	default:
		return RGB{}, fmt.Errorf("%w: #%s", ErrSyntax, h)
	}
	return RGB{float64(r) / 255, float64(g) / 255, float64(b) / 255, float64(a) / 255}, nil
}

// arg is one function argument.
type arg struct {
	none    bool
	pct     bool
	unit    string // "" or an angle unit
	v       float64
	isSlash bool // the "/" before alpha
}

// splitArgs splits "10 20 30 / 50%" or "10, 20, 30, 0.5". legacy is set
// for the comma form, which has no slash; its alpha comes fourth.
func splitArgs(s string) ([]arg, bool, error) {
	legacy := strings.Contains(s, ",")
	var toks []string
	if legacy {
		for _, t := range strings.Split(s, ",") {
			t = strings.TrimSpace(t)
			if t == "" || strings.ContainsAny(t, " \t\n/") {
				return nil, false, ErrSyntax
			}
			toks = append(toks, t)
		}
	} else {
		s = strings.ReplaceAll(s, "/", " / ")
		toks = strings.Fields(s)
	}
	out := make([]arg, 0, len(toks))
	for _, t := range toks {
		if t == "/" {
			out = append(out, arg{isSlash: true})
			continue
		}
		if t == "none" {
			if legacy {
				return nil, false, ErrSyntax
			}
			out = append(out, arg{none: true})
			continue
		}
		a := arg{}
		num := t
		switch {
		case strings.HasSuffix(t, "%"):
			a.pct, num = true, t[:len(t)-1]
		case strings.HasSuffix(t, "grad"):
			a.unit, num = "grad", t[:len(t)-4]
		case strings.HasSuffix(t, "deg"), strings.HasSuffix(t, "rad"):
			a.unit, num = t[len(t)-3:], t[:len(t)-3]
		case strings.HasSuffix(t, "turn"):
			a.unit, num = "turn", t[:len(t)-4]
		}
		if num == "" || strings.ContainsAny(num, "_xXpP") || strings.Contains(num, "inf") || strings.Contains(num, "nan") {
			return nil, false, ErrSyntax
		}
		v, err := strconv.ParseFloat(num, 64)
		if err != nil || math.IsInf(v, 0) {
			return nil, false, ErrSyntax
		}
		a.v = v
		out = append(out, a)
	}
	return out, legacy, nil
}

// channels splits args into three channels and an optional alpha.
func channels(args []arg, legacy bool) (ch [3]arg, alpha *arg, ok bool) {
	if legacy {
		if len(args) != 3 && len(args) != 4 {
			return ch, nil, false
		}
		copy(ch[:], args)
		if len(args) == 4 {
			alpha = &args[3]
		}
		return ch, alpha, true
	}
	switch {
	case len(args) == 3:
	case len(args) == 5 && args[3].isSlash:
		alpha = &args[4]
	default:
		return ch, nil, false
	}
	for _, a := range args[:3] {
		if a.isSlash {
			return ch, nil, false
		}
	}
	copy(ch[:], args)
	if alpha != nil && alpha.isSlash {
		return ch, nil, false
	}
	return ch, alpha, true
}

func alphaOf(a *arg) (float64, bool) {
	if a == nil {
		return 1, true
	}
	if a.unit != "" {
		return 0, false
	}
	v := a.v
	if a.none {
		v = 0
	} else if a.pct {
		v /= 100
	}
	return min(max(v, 0), 1), true
}

// hue reads a hue argument in degrees.
func hue(a arg) (float64, bool) {
	if a.none {
		return 0, true
	}
	if a.pct {
		return 0, false
	}
	h := hueDegrees(a.v, a.unit)
	if math.IsInf(h, 0) {
		// A huge finite angle such as 1e308turn overflows when
		// converted, and cos/sin of Inf is NaN (#270): reduce it to
		// one turn first. Ordinary angles convert unchanged.
		h = hueDegrees(math.Mod(a.v, 360/hueDegrees(1, a.unit)), a.unit)
	}
	if math.IsInf(h, 0) || math.IsNaN(h) {
		return 0, false
	}
	// Reduce to [0, 360): LCH and OKLCH convert the hue to radians,
	// where a huge finite hue such as 1e308 would overflow too.
	return normHue(h), true
}

// hueDegrees converts an angle in unit ("" means degrees) to degrees.
func hueDegrees(v float64, unit string) float64 {
	switch unit {
	case "rad":
		return v * 180 / math.Pi
	case "grad":
		return v * 0.9
	case "turn":
		return v * 360
	}
	return v
}

// num reads a number or percentage; pctScale is what 100% means.
func num(a arg, pctScale float64) (float64, bool) {
	if a.unit != "" {
		return 0, false
	}
	switch {
	case a.none:
		return 0, true
	case a.pct:
		return a.v / 100 * pctScale, true
	}
	return a.v, true
}

func parseFunc(name string, args []arg, legacy bool) (RGB, bool) {
	ch, alphaArg, ok := channels(args, legacy)
	if !ok {
		return RGB{}, false
	}
	alpha, ok := alphaOf(alphaArg)
	if !ok {
		return RGB{}, false
	}
	switch name {
	case "rgb", "rgba":
		var v [3]float64
		for i, a := range ch {
			if legacy && a.pct != ch[0].pct {
				return RGB{}, false // all numbers or all percentages
			}
			x, ok := num(a, 255)
			if !ok {
				return RGB{}, false
			}
			v[i] = min(max(x, 0), 255) / 255
		}
		return RGB{v[0], v[1], v[2], alpha}, true
	case "hsl", "hsla", "hwb":
		if legacy && name == "hwb" {
			return RGB{}, false
		}
		h, ok := hue(ch[0])
		if !ok {
			return RGB{}, false
		}
		var v [2]float64
		for i, a := range ch[1:] {
			if legacy && !a.pct {
				return RGB{}, false
			}
			x, ok := num(a, 100)
			if !ok {
				return RGB{}, false
			}
			v[i] = x / 100
		}
		if name == "hwb" {
			return HWB{h, max(v[0], 0), max(v[1], 0), alpha}.RGB().Clip(), true
		}
		return HSL{h, min(max(v[0], 0), 1), min(max(v[1], 0), 1), alpha}.RGB().Clip(), true
	case "lab", "oklab", "lch", "oklch":
		if legacy {
			return RGB{}, false
		}
		lScale, abScale := 100.0, 125.0
		if name == "oklab" || name == "oklch" {
			lScale, abScale = 1, 0.4
		}
		polar := name == "lch" || name == "oklch"
		if polar {
			abScale = 150
			if name == "oklch" {
				abScale = 0.4
			}
		}
		l, ok1 := num(ch[0], lScale)
		a, ok2 := num(ch[1], abScale)
		if !ok1 || !ok2 {
			return RGB{}, false
		}
		l = min(max(l, 0), lScale)
		// Browsers saturate absurd chroma; unbounded, 1e300 overflows the
		// cubes in the conversions to Inf and NaN, which Parse must not
		// return.
		const maxAB = 1e6
		a = min(max(a, -maxAB), maxAB)
		if polar {
			h, ok := hue(ch[2])
			if !ok {
				return RGB{}, false
			}
			a = max(a, 0)
			if name == "lch" {
				return LCH{l, a, h, alpha}.RGB(), true
			}
			return OKLCH{l, a, h, alpha}.RGB(), true
		}
		b, ok := num(ch[2], abScale)
		if !ok {
			return RGB{}, false
		}
		b = min(max(b, -maxAB), maxAB)
		if name == "lab" {
			return Lab{l, a, b, alpha}.RGB(), true
		}
		return OKLab{l, a, b, alpha}.RGB(), true
	}
	return RGB{}, false
}

// Hex returns "#rrggbb", or "#rrggbbaa" when the colour is not opaque,
// after clipping and rounding to 8 bits.
func (c RGB) Hex() string {
	n := c.NRGBA()
	if n.A == 255 {
		return fmt.Sprintf("#%02x%02x%02x", n.R, n.G, n.B)
	}
	return fmt.Sprintf("#%02x%02x%02x%02x", n.R, n.G, n.B, n.A)
}

// String returns the colour as CSS: Hex for colours in sRGB, otherwise
// oklch(), which keeps colours sRGB cannot show.
func (c RGB) String() string {
	if c.InGamut() {
		return c.Hex()
	}
	o := c.OKLCH()
	if !finite(o.L) || !finite(o.C) || !finite(o.H) {
		// oklch(NaN ...) is not CSS and Parse rejects it; Hex gives the
		// colour NRGBA does (NaN channels count as 0).
		return c.Hex()
	}
	if c.Alpha >= 1 {
		return fmt.Sprintf("oklch(%s %s %s)", fmtNum(o.L), fmtNum(o.C), fmtNum(o.H))
	}
	return fmt.Sprintf("oklch(%s %s %s / %s)", fmtNum(o.L), fmtNum(o.C), fmtNum(o.H), fmtNum(c.Alpha))
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func fmtNum(v float64) string { return strconv.FormatFloat(math.Round(v*1e4)/1e4, 'f', -1, 64) }
