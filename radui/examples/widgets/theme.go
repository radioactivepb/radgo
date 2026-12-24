package main

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radlib/encoding/toml"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
)

// look is the gallery's current theme choice: a scheme and the design
// tokens the theme is made from.
type look struct {
	root   *widget.Root
	base   *widget.Theme // fonts; scheme and tokens come from here
	scheme widget.Scheme
	tokens widget.Tokens
	// onChange runs after the theme changed, by apply or with the
	// desktop, to update controls showing the look.
	onChange []func()
}

// apply sets the root's theme from the scheme and tokens.
func (l *look) apply() {
	l.root.SetTheme(l.base.WithScheme(l.scheme).WithTokens(l.tokens))
}

// themePage is a live editor for the theme's design tokens, with the
// palette and type scale they produce.
func themePage(l *look, say func(string)) widget.Widget {
	accent := widget.NewColorButton(widget.LightPalette.Accent, func(c gfx.Color) { l.tokens.Accent = c; l.apply() })
	neutral := widget.NewColorButton(gfx.RGB(128, 128, 128), func(c gfx.Color) { l.tokens.Neutral = c; l.apply() })
	accent.Picker().SetSwatches([]gfx.Color{
		gfx.RGB(38, 112, 222), gfx.RGB(0, 150, 136), gfx.RGB(60, 170, 80), gfx.RGB(230, 140, 30),
		gfx.RGB(204, 46, 46), gfx.RGB(200, 40, 120), gfx.RGB(130, 80, 200), gfx.RGB(60, 60, 70),
	})
	neutral.Picker().SetSwatches([]gfx.Color{
		gfx.RGB(128, 128, 128), gfx.RGB(150, 110, 70), gfx.RGB(70, 110, 150), gfx.RGB(90, 140, 100), gfx.RGB(140, 90, 140),
	})
	dark := widget.NewSwitch("Dark", func(on bool) {
		l.root.FollowSystem = false
		l.scheme = widget.Light
		if on {
			l.scheme = widget.Dark
		}
		l.apply()
	})
	radius := widget.NewSlider(0, 16, 5, func(v float64) {
		l.tokens.Radius, l.tokens.Square = v, v == 0
		l.apply()
	})
	fontSize := widget.NewSpinBox(10, 24, 14, 1, func(v float64) { l.tokens.FontSize = v; l.apply() })
	density := widget.NewSlider(-1, 1, 0, func(v float64) { l.tokens.Density = v; l.apply() })
	contrast := widget.NewSlider(0, 1, 0, func(v float64) { l.tokens.Contrast = v; l.apply() })
	ratios := []float64{0, 1.125, 1.2, 1.25, 1.333}
	ratio := widget.NewDropdown([]string{"Built-in", "1.125", "1.2", "1.25", "1.333"}, 0, func(i int) {
		l.tokens.TypeRatio = ratios[i]
		l.apply()
	})
	reset := widget.NewButton("Reset", func() {
		l.tokens = widget.Tokens{}
		accent.SetColor(widget.LightPalette.Accent)
		neutral.SetColor(gfx.RGB(128, 128, 128))
		radius.SetValue(5)
		fontSize.SetValue(14)
		density.SetValue(0)
		contrast.SetValue(0)
		ratio.Select(0)
		l.apply()
	})
	copyGo := widget.NewButton("Copy as Go", nil)
	copyGo.OnClick = func() {
		l.root.SetClipboard(tokensGo(l.tokens))
		say("Copied the tokens as Go")
	}
	copyTOML := widget.NewButton("Copy as TOML", nil)
	copyTOML.OnClick = func() {
		b, err := toml.Marshal(l.tokens)
		if err != nil {
			say(err.Error())
			return
		}
		l.root.SetClipboard(string(b))
		say("Copied the tokens as TOML, for a theme file")
	}
	l.onChange = append(l.onChange, func() { dark.SetOn(l.scheme == widget.Dark) })
	l.onChange = append(l.onChange, func() {
		// The accent the window uses: the one picked here, the desktop's
		// (Root.FollowSystem), or the palette's.
		t := l.root.Theme()
		c := t.Tokens().Accent
		if c == (gfx.Color{}) {
			c = t.Accent
		}
		if accent.Color() != c {
			accent.SetColor(c)
		}
	})

	editor := widget.Form(
		"Accent", accent,
		"Neutral tint", neutral,
		"Scheme", dark,
		"Corner radius", radius,
		"Font size", fontSize,
		"Density", density,
		"Contrast", contrast,
		"Heading scale", ratio,
	)
	left := widget.Column(
		widget.NewHeading("Design tokens"),
		widget.NewParagraph("Every colour and size below comes from these few tokens. Change one and all widgets restyle, in light and dark."),
		editor,
		widget.Row(reset, copyGo, copyTOML),
	).WithAlign(widget.AlignStretch)
	left.MaxW = 360

	var roles []widget.Widget
	for _, r := range []struct {
		role widget.TypeRole
		name string
	}{
		{widget.TypeH1, "Heading 1"}, {widget.TypeH2, "Heading 2"}, {widget.TypeH3, "Heading 3"},
		{widget.TypeTitle, "Title"}, {widget.TypeBody, "Body text"}, {widget.TypeLabel, "Label"},
		{widget.TypeSmall, "Small text"}, {widget.TypeCaption, "Caption"}, {widget.TypeCode, "code := 42"},
	} {
		lb := widget.NewLabel(r.name)
		lb.Role = r.role
		roles = append(roles, lb)
	}
	right := widget.Column(
		widget.NewHeading("Palette"),
		&swatches{},
		widget.NewHeading("Type scale"),
		widget.Column(roles...).WithGap(4),
		widget.NewHeading("Sample"),
		widget.Row(
			widget.NewButton("Button", nil), widget.NewPrimaryButton("Primary", nil),
			widget.NewCheckbox("Check", nil), widget.NewSwitch("Switch", nil),
		).WithAlign(widget.AlignCenter),
		widget.Row(widget.Grow(widget.NewTextField("Text field"), 1), widget.NewDropdown([]string{"One", "Two"}, 0, nil)),
	).WithAlign(widget.AlignStretch)
	return widget.NewScrollView(widget.Row(left, widget.Grow(right, 1)).WithGap(32).WithPadding(widget.Pad(16)))
}

// swatches paints the theme's palette: a custom widget that reads the
// theme like the built-in ones do.
type swatches struct{ widget.Base }

func (s *swatches) entries() []struct {
	name string
	c    gfx.Color
} {
	t := s.Theme()
	return []struct {
		name string
		c    gfx.Color
	}{
		{"Window", t.Window}, {"Surface", t.Surface}, {"Field", t.Field}, {"Control", t.Control},
		{"Text", t.Text}, {"TextMuted", t.TextMuted}, {"Border", t.Border}, {"BorderStrong", t.BorderStrong},
		{"Accent", t.Accent}, {"AccentHover", t.AccentHover}, {"Selection", t.Selection}, {"TooltipBg", t.TooltipBg},
		{"Danger", t.Danger}, {"Warning", t.Warning}, {"Success", t.Success}, {"Hover", t.Hover},
	}
}

const swatchW, swatchCols = 96.0, 4

func (s *swatches) Measure(c widget.Constraints) widget.Size {
	t := s.Theme()
	rows := (len(s.entries()) + swatchCols - 1) / swatchCols
	return c.Clamp(widget.Size{W: swatchCols * (swatchW + t.Spacing), H: float64(rows) * (t.ControlHeight + t.TypeSize(widget.TypeCaption) + 10)})
}

func (s *swatches) Paint(p *widget.Painter) {
	t := s.Theme()
	face := t.Font(widget.TypeCaption)
	rowH := t.ControlHeight + t.TypeSize(widget.TypeCaption) + 10
	for i, e := range s.entries() {
		x := float64(i%swatchCols) * (swatchW + t.Spacing)
		y := float64(i/swatchCols) * rowH
		r := gfx.Rect{X: x, Y: y, W: swatchW, H: t.ControlHeight}
		p.FillRound(r, t.Radius, e.c)
		p.StrokeRound(r, t.Radius, 1, t.Border)
		p.DrawText(face, e.name, x, y+t.ControlHeight+3, t.TextMuted)
	}
}

// tokensGo writes tk as a Go composite literal.
func tokensGo(tk widget.Tokens) string {
	var b strings.Builder
	b.WriteString("widget.Tokens{")
	col := func(name string, c gfx.Color) {
		if c.A != 0 {
			fmt.Fprintf(&b, "%s: gfx.RGB(%d, %d, %d), ", name, c.R, c.G, c.B)
		}
	}
	num := func(name string, v float64) {
		if v != 0 {
			fmt.Fprintf(&b, "%s: %g, ", name, v)
		}
	}
	col("Accent", tk.Accent)
	col("Neutral", tk.Neutral)
	num("Contrast", tk.Contrast)
	num("FontSize", tk.FontSize)
	num("TypeRatio", tk.TypeRatio)
	num("Radius", tk.Radius)
	if tk.Square {
		b.WriteString("Square: true, ")
	}
	num("Density", tk.Density)
	return strings.TrimSuffix(b.String(), ", ") + "}"
}
