package widget

import (
	"math"

	"git.radon.win/radon/radlib-go/v2/image/colorspace"
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/text"
)

// Tokens are the design decisions a Theme is made from: a few seed
// colours and base sizes. Theme.WithTokens derives every palette colour
// (for both schemes) and every metric from them, so one token restyles
// all widgets consistently, and switching between light and dark keeps
// the restyle. The zero value gives the built-in look; zero fields mean
// their defaults.
//
//	t := theme.WithTokens(widget.Tokens{
//		Accent:  gfx.RGB(0, 150, 136), // teal
//		Neutral: gfx.RGB(120, 110, 100), // warm greys
//		Radius:  8,
//		Density: -1, // compact
//	})
//	root.SetTheme(t)
//
// Tokens can be kept in a theme file: colours read and write as CSS hex
// text ("#009688"), keys are lower case with underscores (font_size) in
// every format, and zero fields are left out, so a file lists only what
// it changes:
//
//	var tk widget.Tokens
//	err := json.Unmarshal([]byte(`{"accent": "#009688", "radius": 8}`), &tk)
//
// The same works with radlib-go's encoding/toml.
//
// For changes tokens do not cover, copy the theme and set fields (a
// Palette colour, a TypeScale entry), or give part of the tree its own
// theme with Base.SetTheme.
type Tokens struct {
	// Accent is the brand colour: default buttons, checked boxes, focus
	// rings and selections derive from it. Zero is the built-in blue.
	Accent gfx.Color `json:"accent,omitzero" toml:"accent,omitzero"`
	// Neutral tints the greys (backgrounds, borders, text): only its hue
	// and chroma count, so any colour of the wanted hue works, and its
	// chroma is capped to keep greys grey. Zero keeps them cool grey.
	Neutral gfx.Color `json:"neutral,omitzero" toml:"neutral,omitzero"`
	// Danger, Warning and Success are the status colours; each is
	// adjusted per scheme to stay readable. Zero keeps the built-ins.
	Danger  gfx.Color `json:"danger,omitzero" toml:"danger,omitzero"`
	Warning gfx.Color `json:"warning,omitzero" toml:"warning,omitzero"`
	Success gfx.Color `json:"success,omitzero" toml:"success,omitzero"`
	// Contrast, from 0 to 1, darkens text and borders in the light
	// scheme and lightens them in the dark one, for readability.
	Contrast float64 `json:"contrast,omitzero" toml:"contrast,omitzero"`

	// FontSize is the body text size in logical pixels; default 14.
	// Control heights and the type scale follow it.
	FontSize float64 `json:"font_size,omitzero" toml:"font_size,omitzero"`
	// TypeRatio, if set, makes the heading sizes a geometric scale with
	// this ratio between levels (1.2 is gentle, 1.333 bold); zero keeps
	// the built-in heading sizes.
	TypeRatio float64 `json:"type_ratio,omitzero" toml:"type_ratio,omitzero"`
	// Unit is the spacing unit in logical pixels; default 4. The gap
	// between widgets is 2 units and control padding 2.5.
	Unit float64 `json:"unit,omitzero" toml:"unit,omitzero"`
	// Radius is the corner radius of controls; default 5. Menus, popovers
	// and toasts use 1.4 to 1.6 times it. Set Square for square corners.
	Radius float64 `json:"radius,omitzero" toml:"radius,omitzero"`
	Square bool    `json:"square,omitzero" toml:"square,omitzero"`
	// Density, from -1 (compact) to 1 (comfortable), scales control
	// heights and padding; 0 is the default.
	Density float64 `json:"density,omitzero" toml:"density,omitzero"`
}

// Limits Tokens.Clamped enforces on the numeric tokens.
const (
	minFontSize  = 6.0
	maxFontSize  = 96.0
	maxUnit      = 32.0
	maxRadius    = 64.0
	maxTypeRatio = 3.0
)

// Clamped returns tk with every numeric token brought into its valid
// range, so a theme file or a slider can never produce a negative size
// or a NaN. Theme.WithTokens applies it, and Theme.Tokens returns the
// clamped result. The rules:
//
//   - NaN, infinite and non-positive FontSize, Unit and Radius mean
//     "unset" (zero, the default); FontSize is then limited to 6..96,
//     Unit to at most 32 and Radius to at most 64 logical pixels.
//   - Contrast is limited to 0..1 and Density to -1..1; NaN becomes 0.
//   - TypeRatio must be above 1 and at most 3; NaN, infinite and other
//     values mean "unset" (zero, the built-in heading sizes).
//
// Colours cannot be out of range: a channel is a byte, and an alpha of
// zero means unset.
func (tk Tokens) Clamped() Tokens {
	tk.FontSize = clampToken(tk.FontSize, minFontSize, maxFontSize)
	tk.Unit = clampToken(tk.Unit, 0, maxUnit)
	tk.Radius = clampToken(tk.Radius, 0, maxRadius)
	tk.Contrast = clampRange(tk.Contrast, 0, 1)
	tk.Density = clampRange(tk.Density, -1, 1)
	if r := tk.TypeRatio; !(r > 1) || math.IsInf(r, 0) {
		tk.TypeRatio = 0
	} else {
		tk.TypeRatio = min(r, maxTypeRatio)
	}
	return tk
}

// clampToken returns 0 (unset) for NaN, infinite and non-positive v,
// and otherwise v limited to lo..hi.
func clampToken(v, lo, hi float64) float64 {
	if !(v > 0) || math.IsInf(v, 0) {
		return 0
	}
	return max(lo, min(hi, v))
}

// clampRange limits v to lo..hi, mapping NaN to 0.
func clampRange(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	return max(lo, min(hi, v))
}

func (tk Tokens) fontSize() float64 { return orDefault(tk.FontSize, 14) }
func (tk Tokens) unit() float64     { return orDefault(tk.Unit, 4) }

func (tk Tokens) radius() float64 {
	if tk.Square {
		return 0
	}
	return orDefault(tk.Radius, 5)
}

func orDefault(v, d float64) float64 {
	if v > 0 {
		return v
	}
	return d
}

// density returns the factor control heights and padding scale by.
func (tk Tokens) density() float64 {
	return 1 + 0.2*clampRange(tk.Density, -1, 1)
}

// Palette returns the colours for scheme s.
func (tk Tokens) Palette(s Scheme) Palette {
	p := LightPalette
	if s == Dark {
		p = DarkPalette
	}
	if tk.Neutral.A != 0 {
		n := colorspace.FromColor(tk.Neutral).OKLCH()
		for _, c := range []*gfx.Color{
			&p.Window, &p.Surface, &p.Field, &p.Control, &p.ControlHover, &p.ControlPress,
			&p.Text, &p.TextMuted, &p.TextDisabled, &p.Border, &p.BorderStrong,
			&p.SelectionText, &p.TooltipBg, &p.TooltipText, &p.SelectionInactive,
		} {
			*c = tint(*c, n)
		}
	}
	if tk.Accent.A != 0 {
		accentColors(&p, tk.Accent, s)
	}
	if tk.Danger.A != 0 {
		p.Danger = statusColor(tk.Danger, s)
	}
	if tk.Warning.A != 0 {
		p.Warning = statusColor(tk.Warning, s)
	}
	if tk.Success.A != 0 {
		p.Success = statusColor(tk.Success, s)
	}
	if c := clampRange(tk.Contrast, 0, 1); c > 0 {
		end := gfx.RGB(0, 0, 0)
		if s == Dark {
			end = gfx.RGB(255, 255, 255)
		}
		p.Text = Mix(p.Text, end, c)
		p.TextMuted = Mix(p.TextMuted, p.Text, c*0.5)
		p.TextDisabled = Mix(p.TextDisabled, p.TextMuted, c*0.3)
		p.Border = Mix(p.Border, p.Text, c*0.25)
		p.BorderStrong = Mix(p.BorderStrong, p.Text, c*0.35)
	}
	return p
}

// tint gives grey c the hue of n, with a chroma that fades to zero at
// black and white.
func tint(c gfx.Color, n colorspace.OKLCH) gfx.Color {
	o := colorspace.FromColor(c).OKLCH()
	o.H = n.H
	o.C = min(n.C, 0.025) * 4 * o.L * (1 - o.L)
	r := o.RGB().MapToGamut().NRGBA()
	return gfx.RGBA(r.R, r.G, r.B, c.A)
}

// accentColors sets the accent, its hover, the text on it and the
// selection from c.
func accentColors(p *Palette, c gfx.Color, s Scheme) {
	c.A = 255
	p.Accent = c
	lum := (299*int(c.R) + 587*int(c.G) + 114*int(c.B)) / 1000
	if s == Dark {
		p.AccentHover = Mix(c, gfx.RGB(255, 255, 255), 0.15)
		p.Selection = Mix(p.Field, c, 0.45)
	} else {
		p.AccentHover = Mix(c, gfx.RGB(0, 0, 0), 0.12)
		p.Selection = Mix(p.Field, c, 0.3)
	}
	p.AccentText = gfx.RGB(255, 255, 255)
	if lum > 160 {
		p.AccentText = gfx.RGB(20, 20, 20)
	}
}

// statusColor keeps a status colour readable on the scheme's
// backgrounds: not too light in the light scheme, not too dark in the
// dark one.
func statusColor(c gfx.Color, s Scheme) gfx.Color {
	o := colorspace.FromColor(c).OKLCH()
	if s == Dark {
		o.L = max(o.L, 0.7)
	} else {
		o.L = min(o.L, 0.58)
	}
	r := o.RGB().MapToGamut().NRGBA()
	return gfx.RGB(r.R, r.G, r.B)
}

// TypeRole names a kind of text in the type scale.
type TypeRole uint8

// TypeRole values.
const (
	TypeBody    TypeRole = iota // running text
	TypeCaption                 // status bars and other small print
	TypeSmall                   // tooltips, secondary lines
	TypeLabel                   // small bold labels: table headers, group titles
	TypeTitle                   // headings in the UI (NewHeading)
	TypeCode                    // code and other monospace text
	TypeH1                      // document headings, levels 1 to 6
	TypeH2
	TypeH3
	TypeH4
	TypeH5
	TypeH6
	// NumTypeRoles is the number of roles.
	NumTypeRoles
)

// TypeSpec is how one role's text looks.
type TypeSpec struct {
	// Scale is the size as a multiple of Theme.FontSize, so the whole
	// scale follows the body size.
	Scale float64
	Style FontStyle
}

// TypeScale holds a TypeSpec for each role, indexed by TypeRole.
type TypeScale [NumTypeRoles]TypeSpec

// defaultTypeScale is the built-in type scale.
var defaultTypeScale = TypeScale{
	TypeBody:    {1, Regular},
	TypeCaption: {6.0 / 7, Regular},
	TypeSmall:   {0.9, Regular},
	TypeLabel:   {0.92, Bold},
	TypeTitle:   {1.3, Bold},
	TypeCode:    {1, Mono},
	TypeH1:      {1.9, Bold},
	TypeH2:      {1.5, Bold},
	TypeH3:      {1.25, Bold},
	TypeH4:      {1.1, Bold},
	TypeH5:      {1, Bold},
	TypeH6:      {0.9, Bold},
}

// typeScale returns the type scale the tokens give.
func (tk Tokens) typeScale() TypeScale {
	ts := defaultTypeScale
	if r := tk.TypeRatio; r > 1 {
		for i := 0; i < 6; i++ {
			ts[TypeH1+TypeRole(i)].Scale = math.Pow(r, float64(4-i))
		}
		ts[TypeH6].Scale = 1 / math.Sqrt(r)
		ts[TypeTitle].Scale = r * r
	}
	return ts
}

// TypeSize returns the size of role's text in logical pixels.
func (t *Theme) TypeSize(role TypeRole) float64 {
	sc := 1.0
	if role < NumTypeRoles && t.Type[role].Scale > 0 {
		sc = t.Type[role].Scale
	}
	return math.Round(t.FontSize*sc*100) / 100
}

// Font returns the face for role's text.
func (t *Theme) Font(role TypeRole) *text.Face {
	st := Regular
	if role < NumTypeRoles {
		st = t.Type[role].Style
	}
	return t.Face(st, t.TypeSize(role))
}

// Tokens returns the tokens the theme was made from (the zero Tokens
// for a theme made by NewTheme, with Accent set by WithAccent).
func (t *Theme) Tokens() Tokens { return t.tokens }

// WithTokens returns a copy of t restyled by tk: its palette for t's
// scheme, sizes, spacing, corner radius and type scale. The copy keeps
// the fonts. WithScheme on the result keeps the tokens. Out-of-range
// values are clamped first, see Tokens.Clamped.
func (t *Theme) WithTokens(tk Tokens) *Theme {
	n := *t
	n.faces = t.faces
	n.applyTokens(tk)
	return &n
}

// applyTokens sets everything tokens decide.
func (t *Theme) applyTokens(tk Tokens) {
	tk = tk.Clamped()
	t.tokens = tk
	t.Palette = tk.Palette(t.Scheme)
	fs, u, d := tk.fontSize(), tk.unit(), tk.density()
	t.FontSize = fs
	t.Radius = tk.radius()
	t.ControlHeight = math.Round(fs * 30 / 14 * d)
	t.Spacing = 2 * u
	t.Padding = 2.5 * u * d
	t.BorderWidth = 1
	t.FocusWidth = 2
	t.Type = tk.typeScale()
}
