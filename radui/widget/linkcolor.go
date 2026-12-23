package widget

import (
	"git.radon.win/radon/radgo/radlib/image/colorspace"
	"git.radon.win/radon/radgo/radui/gfx"
)

// linkContrast is the least contrast ratio a link's colour has with the
// background it is drawn on (WCAG AA for text).
const linkContrast = 4.5

// pageColor is the background assumed for text that does not know what it
// sits on: the hardest of the theme's plain backgrounds for a link, which
// is the raised surface on a dark theme and the window on a light one.
func (t *Theme) pageColor() gfx.Color {
	if t.Scheme == Dark {
		return t.Surface
	}
	return t.Window
}

// linkColor returns the colour of link text on bg: the accent, with its
// hue kept and its lightness moved as little as it takes to be read.
// Desktops let people pick accents that are far too dark or light for
// text.
func (t *Theme) linkColor(bg gfx.Color) gfx.Color {
	back := colorspace.FromColor(bg)
	reads := func(c gfx.Color) bool {
		return colorspace.Contrast(colorspace.FromColor(c), back) >= linkContrast
	}
	if reads(t.Accent) {
		return t.Accent
	}
	// Lighten on a dark background, darken on a light one. Black or white
	// always reaches the ratio against any colour.
	end, best := 0.0, gfx.RGB(0, 0, 0)
	if white := gfx.RGB(255, 255, 255); colorspace.Contrast(colorspace.FromColor(white), back) >
		colorspace.Contrast(colorspace.FromColor(best), back) {
		end, best = 1, white
	}
	o := colorspace.FromColor(t.Accent).OKLCH()
	from, to := o.L, end
	for range 12 {
		o.L = (from + to) / 2
		n := o.RGB().MapToGamut().NRGBA()
		if c := gfx.RGB(n.R, n.G, n.B); reads(c) {
			best, to = c, o.L
		} else {
			from = o.L
		}
	}
	return best
}

// over returns c painted over the opaque colour bg.
func over(c, bg gfx.Color) gfx.Color {
	a := float64(c.A) / 255
	c.A = 255
	return Mix(bg, c, a)
}
