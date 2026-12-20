package chart

import (
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
)

// Palette is the colours that series, bars and slices without a colour
// of their own take, in this order.
type Palette [8]gfx.Color

// LightPalette and DarkPalette are the default palettes, picked by the
// theme's Scheme: blue, orange, aqua, yellow, magenta, green, violet
// and red, in separate steps for light and dark backgrounds (not one
// set inverted). Each colour has a contrast of at least 3:1 against
// the theme's window and field colours, and neighbouring slots stay
// apart for red-green colour blindness too (the package tests check
// both). Copy them to change a colour; do not modify them.
var (
	LightPalette = Palette{
		gfx.RGB(38, 112, 222), // blue, the light Accent
		gfx.RGB(206, 92, 0),   // orange
		gfx.RGB(0, 128, 128),  // aqua
		gfx.RGB(156, 114, 0),  // yellow
		gfx.RGB(190, 40, 150), // magenta
		gfx.RGB(46, 125, 50),  // green
		gfx.RGB(118, 70, 222), // violet
		gfx.RGB(210, 40, 40),  // red
	}
	DarkPalette = Palette{
		gfx.RGB(76, 146, 245),  // blue, the dark Accent
		gfx.RGB(250, 146, 60),  // orange
		gfx.RGB(45, 205, 190),  // aqua
		gfx.RGB(240, 200, 40),  // yellow
		gfx.RGB(240, 110, 190), // magenta
		gfx.RGB(90, 210, 110),  // green
		gfx.RGB(170, 140, 250), // violet
		gfx.RGB(250, 110, 110), // red
	}
)

// paletteFor returns p, or the default palette for th's scheme when p
// is nil.
func paletteFor(p *Palette, th *widget.Theme) *Palette {
	if p != nil {
		return p
	}
	if th != nil && th.Scheme == widget.Dark {
		return &DarkPalette
	}
	return &LightPalette
}
