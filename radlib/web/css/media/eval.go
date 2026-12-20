package media

import (
	"math"
	"strings"

	"git.radon.win/radon/radgo/radlib/web/css"
)

// Env describes the device and user preferences that media queries
// test. Numeric fields are taken literally (a zero Color means a
// monochrome or colorless device); string fields left empty take the
// usual default given in their comment. [Screen] returns a typical
// desktop setup.
type Env struct {
	// Type is the media type: "screen" (default) or "print".
	Type string
	// Width and Height are the viewport size in CSS px (including any
	// scrollbar); DeviceWidth and DeviceHeight the screen size,
	// defaulting to the viewport when zero.
	Width, Height             float64
	DeviceWidth, DeviceHeight float64
	// Resolution is the device pixel ratio in dppx; zero means 1.
	Resolution float64
	// FontSize is the initial font size in px for em, rem, ex, ch and
	// similar units; zero means 16.
	FontSize float64
	// Length, if set, converts relative lengths (v of unit) to px
	// before the built-in approximations (ex and ch as half an em, lh as
	// 1.2em, viewport units from Width and Height).
	Length func(v float64, unit string) (px float64, ok bool)

	// Color is bits per color component, ColorIndex the number of
	// palette entries, Monochrome bits per pixel of a monochrome device.
	Color, ColorIndex, Monochrome int
	// ColorGamut: "srgb" (default), "p3" or "rec2020".
	ColorGamut string
	// Pointer and Hover describe the primary input: "none" (default),
	// "coarse" or "fine", and "none" (default) or "hover". AnyPointer and
	// AnyHover default to them.
	Pointer, AnyPointer, Hover, AnyHover string
	// Grid reports a grid (character cell) device.
	Grid bool
	// Scan: "progressive" (default) or "interlace". Update: "fast"
	// (default), "slow" or "none". OverflowBlock: "scroll" (default),
	// "paged" or "none". OverflowInline: "scroll" (default) or "none".
	Scan, Update, OverflowBlock, OverflowInline string
	// DynamicRange and VideoDynamicRange: "standard" (default) or
	// "high".
	DynamicRange, VideoDynamicRange string

	// ColorScheme: "light" (default) or "dark". Contrast:
	// "no-preference" (default), "more", "less" or "custom".
	ColorScheme, Contrast string
	// The prefers-reduced-* preferences.
	ReducedMotion, ReducedTransparency, ReducedData bool
	// ForcedColors and InvertedColors report those system modes.
	ForcedColors, InvertedColors bool
	// Scripting: "enabled" (default), "initial-only" or "none".
	// DisplayMode: "browser" (default), "fullscreen", "standalone",
	// "minimal-ui" or "picture-in-picture".
	Scripting, DisplayMode string
	// EnvironmentBlending: "opaque" (default), "additive" or
	// "subtractive". NavControls: "none" (default) or "back".
	// DevicePosture: "continuous" (default) or "folded".
	EnvironmentBlending, NavControls, DevicePosture string
	// HorizontalSegments and VerticalSegments count viewport segments
	// on foldable devices; zero means 1.
	HorizontalSegments, VerticalSegments int

	// Custom, if set, is asked first about every feature, and about
	// unknown conditions (f is nil and raw is the original block or
	// function). Return known false to use the built-in rules. Use it
	// for features this package does not know.
	Custom func(f *Feature, raw css.Value) (match, known bool)
}

// Screen returns the environment of a typical desktop browser window
// of the given size: an sRGB 8-bit screen at 1dppx with a fine pointer
// that can hover.
func Screen(width, height float64) *Env {
	return &Env{Width: width, Height: height, Resolution: 1, Color: 8, Pointer: "fine", Hover: "hover"}
}

// Match reports whether the list matches env. An empty list matches.
func (l List) Match(env *Env) bool {
	if len(l) == 0 {
		return true
	}
	for _, q := range l {
		if q.Match(env) {
			return true
		}
	}
	return false
}

// Match reports whether the query matches env. Conditions that
// evaluate to unknown count as false.
func (q *Query) Match(env *Env) bool {
	if q.Invalid {
		return false
	}
	if env == nil {
		env = &Env{}
	}
	r := true
	if q.Type != "" && q.Type != "all" {
		t := env.Type
		if t == "" {
			t = "screen"
		}
		r = q.Type == t
	}
	if r && q.Cond != nil {
		r = q.Cond.Eval(env) == True
	}
	if q.Not {
		r = !r
	}
	return r
}

// Truth is a three-valued result: media conditions use Kleene logic,
// where unknown features make a condition unknown unless the other
// operands decide it.
type Truth uint8

// Truth values.
const (
	False Truth = iota
	True
	Unknown
)

// Eval evaluates the condition against env.
func (c *Condition) Eval(env *Env) Truth {
	switch c.Kind {
	case FeatureCond:
		if env.Custom != nil {
			if m, ok := env.Custom(c.Feature, c.Raw); ok {
				return truth(m)
			}
		}
		return c.Feature.eval(env)
	case NotCond:
		switch c.Children[0].Eval(env) {
		case True:
			return False
		case False:
			return True
		}
		return Unknown
	case AndCond:
		r := True
		for _, x := range c.Children {
			switch x.Eval(env) {
			case False:
				return False
			case Unknown:
				r = Unknown
			}
		}
		return r
	case OrCond:
		r := False
		for _, x := range c.Children {
			switch x.Eval(env) {
			case True:
				return True
			case Unknown:
				r = Unknown
			}
		}
		return r
	case ParensCond:
		return c.Children[0].Eval(env)
	case UnknownCond:
		if env.Custom != nil {
			if m, ok := env.Custom(nil, c.Raw); ok {
				return truth(m)
			}
		}
	}
	return Unknown
}

func truth(b bool) Truth {
	if b {
		return True
	}
	return False
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func orNum(v, def float64) float64 {
	if v == 0 {
		return def
	}
	return v
}

// envValue returns the environment's value of a feature: a number in
// the canonical unit (px, dppx, ratio as a quotient) or a keyword.
func (env *Env) value(name string) (num float64, kw string) {
	switch name {
	case "width":
		return env.Width, ""
	case "height":
		return env.Height, ""
	case "device-width":
		return orNum(env.DeviceWidth, env.Width), ""
	case "device-height":
		return orNum(env.DeviceHeight, env.Height), ""
	case "aspect-ratio":
		return env.Width / env.Height, ""
	case "device-aspect-ratio":
		return orNum(env.DeviceWidth, env.Width) / orNum(env.DeviceHeight, env.Height), ""
	case "resolution", "-webkit-device-pixel-ratio":
		return orNum(env.Resolution, 1), ""
	case "color":
		return float64(env.Color), ""
	case "color-index":
		return float64(env.ColorIndex), ""
	case "monochrome":
		return float64(env.Monochrome), ""
	case "horizontal-viewport-segments":
		return orNum(float64(env.HorizontalSegments), 1), ""
	case "vertical-viewport-segments":
		return orNum(float64(env.VerticalSegments), 1), ""
	case "-webkit-transform-3d":
		return 1, ""
	case "grid":
		if env.Grid {
			return 1, ""
		}
		return 0, ""
	case "orientation":
		if env.Height >= env.Width {
			return 0, "portrait"
		}
		return 0, "landscape"
	case "scan":
		return 0, or(env.Scan, "progressive")
	case "update":
		return 0, or(env.Update, "fast")
	case "overflow-block":
		return 0, or(env.OverflowBlock, "scroll")
	case "overflow-inline":
		return 0, or(env.OverflowInline, "scroll")
	case "color-gamut":
		return 0, or(env.ColorGamut, "srgb")
	case "pointer":
		return 0, or(env.Pointer, "none")
	case "any-pointer":
		return 0, or(env.AnyPointer, or(env.Pointer, "none"))
	case "hover":
		return 0, or(env.Hover, "none")
	case "any-hover":
		return 0, or(env.AnyHover, or(env.Hover, "none"))
	case "dynamic-range":
		return 0, or(env.DynamicRange, "standard")
	case "video-dynamic-range":
		return 0, or(env.VideoDynamicRange, "standard")
	case "prefers-reduced-motion":
		return 0, pref(env.ReducedMotion)
	case "prefers-reduced-transparency":
		return 0, pref(env.ReducedTransparency)
	case "prefers-reduced-data":
		return 0, pref(env.ReducedData)
	case "prefers-contrast":
		return 0, or(env.Contrast, "no-preference")
	case "prefers-color-scheme":
		return 0, or(env.ColorScheme, "light")
	case "forced-colors":
		if env.ForcedColors {
			return 0, "active"
		}
		return 0, "none"
	case "inverted-colors":
		if env.InvertedColors {
			return 0, "inverted"
		}
		return 0, "none"
	case "scripting":
		return 0, or(env.Scripting, "enabled")
	case "display-mode":
		return 0, or(env.DisplayMode, "browser")
	case "environment-blending":
		return 0, or(env.EnvironmentBlending, "opaque")
	case "nav-controls":
		return 0, or(env.NavControls, "none")
	case "device-posture":
		return 0, or(env.DevicePosture, "continuous")
	}
	return 0, ""
}

func pref(reduce bool) string {
	if reduce {
		return "reduce"
	}
	return "no-preference"
}

func (f *Feature) eval(env *Env) Truth {
	def := features[f.Name]
	num, kw := env.value(f.Name)
	switch f.Form {
	case Boolean:
		if def.typ == discreteType && def.keywords != nil {
			return truth(kw != "none" && kw != "no-preference")
		}
		return truth(num != 0 && !math.IsNaN(num))
	case Plain:
		if def.typ == discreteType && def.keywords != nil {
			return truth(kw == f.Value.Ident)
		}
		v, ok := env.number(f.Value, def)
		if !ok {
			return Unknown
		}
		switch f.Prefix {
		case "min":
			return truth(num >= v)
		case "max":
			return truth(num <= v)
		}
		return truth(num == v)
	}
	r := True
	if f.Left != nil {
		v, ok := env.number(f.Left, def)
		if !ok {
			return Unknown
		}
		if !compare(v, f.LeftOp, num) {
			r = False
		}
	}
	if f.Right != nil {
		v, ok := env.number(f.Right, def)
		if !ok {
			return Unknown
		}
		if !compare(num, f.RightOp, v) {
			r = False
		}
	}
	return r
}

func compare(a float64, op Op, b float64) bool {
	switch op {
	case Eq:
		return a == b
	case Lt:
		return a < b
	case Le:
		return a <= b
	case Gt:
		return a > b
	case Ge:
		return a >= b
	}
	return false
}

// number resolves a value to the feature's canonical unit.
func (env *Env) number(v *Value, def featureDef) (float64, bool) {
	switch v.Kind {
	case Number:
		return v.Num, true
	case Ratio:
		if v.Den == 0 {
			if v.Num == 0 {
				return math.NaN(), true
			}
			return math.Inf(1), true
		}
		return v.Num / v.Den, true
	case Ident:
		if v.Ident == "infinite" {
			return math.Inf(1), true
		}
	case Dimension:
		q, ok := (css.Quantity{Value: v.Num, Unit: v.Unit}).Canonical()
		if ok {
			return q.Value, true
		}
		return env.length(v.Num, v.Unit)
	case MathValue:
		q, err := v.Math.Eval(&css.MathEnv{Length: env.length})
		if err != nil {
			return 0, false
		}
		return q.Value, true
	}
	return 0, false
}

// length converts a relative length to px.
func (env *Env) length(v float64, unit string) (float64, bool) {
	if env.Length != nil {
		if px, ok := env.Length(v, unit); ok {
			return px, true
		}
	}
	em := orNum(env.FontSize, 16)
	unit = strings.TrimPrefix(unit, "r") // rem, rch, ... use the same initial font
	w, h := env.Width, env.Height
	switch unit {
	case "em":
		return v * em, true
	case "ex", "ch":
		return v * em / 2, true
	case "cap":
		return v * em * 0.7, true
	case "ic":
		return v * em, true
	case "lh":
		return v * em * 1.2, true
	}
	switch strings.TrimLeft(unit, "sld") {
	case "vw", "vi":
		return v * w / 100, true
	case "vh", "vb":
		return v * h / 100, true
	case "vmin":
		return v * math.Min(w, h) / 100, true
	case "vmax":
		return v * math.Max(w, h) / 100, true
	}
	return 0, false
}
