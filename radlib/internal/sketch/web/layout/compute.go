package layout

import (
	"git.radon.win/radon/radgo/radlib/internal/sketch/web/layout/internal/fontset"
	"git.radon.win/radon/radgo/radlib/web/css"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
)

// Env is what computed values depend on beyond the cascade: the
// viewport, the device scale, the fonts and the user's font-size
// preferences. A [Computer] keeps a copy and never changes it. A new
// viewport size, zoom or device scale therefore means a new Computer and
// a restyle of the document (web/dom's UpdateStyle with the new hook).
//
// All Unit fields are CSS px. The zero Env gives a 0×0 viewport (viewport
// units compute to 0), scale 1, no fonts and the default font sizes.
type Env struct {
	// Viewport is the initial containing block: the basis of vw, vh,
	// vmin, vmax and their s, l and d variants (all equal in Stage 1,
	// which has no dynamic toolbars).
	Viewport Size
	// DeviceScale is device pixels per CSS px, used to snap border
	// widths. Zero, negative or NaN means 1.
	DeviceScale float64
	// Fonts gives an element's first available font for ex, ch, cap,
	// ic and their root variants. Nil uses the fallback ratios CSS
	// Values 4 allows (ex = 0.5em, ch = 0.5em, cap = 0.7em, ic = 1em).
	Fonts *fontset.Set
	// DefaultFontSize is medium: the root font size when nothing sets
	// it. Zero means 16px.
	DefaultFontSize Unit
	// DefaultMonospaceFontSize is medium for a font-family list whose
	// only generic is monospace (browsers keep this 13px rule). Zero
	// means 13px.
	DefaultMonospaceFontSize Unit
	// MinimumFontSize, when positive, is a floor for computed
	// font-size (a user preference). Zero means none.
	MinimumFontSize Unit
	// Dark selects the second colour of light-dark() and the dark
	// system colours.
	Dark bool
}

// Computer turns the cascade's specified values into computed values
// that layout can use, and builds typed styles from them.
//
// Wire [Computer.Func] into the cascade before styling, and pass the
// same Computer to [Config]:
//
//	comp := layout.NewComputer(env)
//	c.Compute = comp.Func()
//
// What the hook computes (CSS Values 4 and the property specs):
//   - font-size: keywords (medium is Env.DefaultFontSize), larger and
//     smaller, em and % of the parent, rem of the root, the minimum
//     font size;
//   - every other length: em, rem, ex, ch, cap, ic, lh, rlh and the
//     root variants against the element's own font; viewport units
//     against Env.Viewport; in, cm, mm, Q, pt and pc to px; math
//     functions with every length resolved, keeping a percentage part;
//   - border, outline and column-rule widths: thin, medium and thick to
//     1, 3 and 5 px, then snapped with [Snapping.BorderWidth], and 0
//     when the matching style is none or hidden;
//   - colours to absolute colours (light-dark(), system colours,
//     relative colours), keeping currentcolor, which is its own computed
//     value in CSS Color 4;
//   - font-weight bolder and lighter (fontset.RelativeWeight), so that
//     children inherit a number;
//   - text-align match-parent, line-height lengths (numbers stay
//     numbers), and the overflow-x/overflow-y pairing.
//
// It leaves used values alone: percentages of the containing block,
// auto sizes and margins, line-height normal, and anything that needs a
// box. Layout resolves those; [Tree.ResolvedValue] reports them for
// getComputedStyle.
//
// A Computer is immutable and safe for concurrent use, as the cascade
// requires of its hook. The zero Computer is usable and behaves as
// NewComputer(Env{}).
type Computer struct {
	env Env
}

// NewComputer returns a Computer for env.
func NewComputer(env Env) *Computer { return &Computer{env: env} }

// Env returns a copy of the environment the Computer was made with.
func (c *Computer) Env() Env { return c.env }

// Func returns the hook for [cascade.Cascade]'s Compute field. Values it
// does not handle are returned unchanged, which is always a correct
// computed value for the cascade. It allocates only when it changes a
// value, and never returns an error: a value it cannot compute (a
// relative unit with no font, a math function that fails) is returned
// unchanged, and [Computer.Style] then treats the property as invalid.
func (c *Computer) Func() cascade.ComputeFunc {
	return func(s *cascade.Style, name string, v []css.Value) []css.Value {
		panic("unimplemented")
	}
}

// Style builds the typed style of an element or pseudo-element from its
// cascade result. s must come from a Cascade whose Compute hook is
// c.Func(); parent is the parent element's (or, for a pseudo-element,
// the originating element's) typed style, nil for the root. A nil s
// gives nil.
//
// The font description comes from fontset.ComputeDescription with the
// computed font-size and lang. Values that do not fit their typed field
// fall back as [ComputedStyle] describes; their property names are
// returned in bad, sorted, for developer tools and [Diagnostic]s. bad is
// nil when every property was understood. The style is still complete
// and usable either way.
//
// Style reads every typed property through s.Value, which is not safe
// for concurrent use on one cascade.Style; call it on the goroutine that
// owns s. [Tree] calls it once per style change and caches the result.
func (c *Computer) Style(s *cascade.Style, parent *ComputedStyle, lang string) (cs *ComputedStyle, bad []string) {
	panic("unimplemented")
}
