package gfx

import "image/color"

// Color is a straight (not premultiplied) 8-bit RGBA color.
type Color struct {
	R, G, B, A uint8
}

// RGB returns an opaque color.
func RGB(r, g, b uint8) Color { return Color{r, g, b, 255} }

// RGBA returns a color with straight alpha.
func RGBA(r, g, b, a uint8) Color { return Color{r, g, b, a} }

// Transparent is fully transparent black.
var Transparent = Color{}

// WithAlpha returns c with its alpha replaced.
func (c Color) WithAlpha(a uint8) Color { c.A = a; return c }

// RGBA implements color.Color, returning premultiplied 16-bit components.
func (c Color) RGBA() (r, g, b, a uint32) {
	p := c.premul()
	return uint32(p.r) * 0x101, uint32(p.g) * 0x101, uint32(p.b) * 0x101, uint32(p.a) * 0x101
}

func (Color) isPaint() {}

// pixel is a premultiplied color.
type pixel struct{ b, g, r, a uint8 }

func (c Color) premul() pixel {
	if c.A == 255 {
		return pixel{c.B, c.G, c.R, 255}
	}
	return pixel{mul255(c.B, c.A), mul255(c.G, c.A), mul255(c.R, c.A), c.A}
}

// toColor converts a premultiplied pixel back to straight alpha.
func (p pixel) toColor() Color {
	switch p.a {
	case 0:
		return Color{}
	case 255:
		return Color{p.r, p.g, p.b, 255}
	}
	un := func(v uint8) uint8 { return uint8((uint32(v)*255 + uint32(p.a)/2) / uint32(p.a)) }
	return Color{un(p.r), un(p.g), un(p.b), p.a}
}

// fromStd converts any color.Color to a premultiplied pixel.
func fromStd(c color.Color) pixel {
	r, g, b, a := c.RGBA()
	return pixel{uint8(b >> 8), uint8(g >> 8), uint8(r >> 8), uint8(a >> 8)}
}

// mul255 returns round(x*y/255).
func mul255(x, y uint8) uint8 {
	t := uint32(x)*uint32(y) + 128
	return uint8((t + t>>8) >> 8)
}

// Paint is what a shape is filled or stroked with. Color is the only Paint
// today; gradients and image patterns will implement it later.
type Paint interface {
	isPaint()
}
