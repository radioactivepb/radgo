package drawing

import (
	"image/color"
	"math"
)

// Color is a 24-bit RGB colour, 8 bits per channel, with no alpha. It
// implements [color.Color] as an opaque colour, so it can be passed to
// image code. The zero Color is black.
//
// In CAD files most colours are an AutoCAD Color Index instead (see
// [Style].ACI). Use [NearestACI] or [BaseACI] to get one from a Color and
// [ACIColor] to go back.
type Color struct{ R, G, B uint8 }

// RGBA implements [color.Color]: each channel scaled to 16 bits, alpha
// 0xffff.
func (c Color) RGBA() (r, g, b, a uint32) {
	return uint32(c.R) * 0x101, uint32(c.G) * 0x101, uint32(c.B) * 0x101, 0xffff
}

// ColorOf converts any colour to a Color, keeping the top 8 bits of each
// channel. Translucent colours come out composited over black, because
// [color.Color] returns alpha-premultiplied values; the alpha itself is
// dropped.
func ColorOf(c color.Color) Color {
	r, g, b, _ := c.RGBA()
	return Color{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}
}

var aciPalette = buildACI()

// ACIColor returns the RGB colour of AutoCAD Color Index i, 0 to 255,
// from AutoCAD's standard palette: 1 to 9 are the named colours (red,
// yellow, green, cyan, blue, magenta, white, dark and light grey), 10 to
// 249 are 24 hues of 10 shades each, and 250 to 255 are greys. Index 7,
// black or white depending on the background, is given as white; index 0
// (ByBlock), 256 (ByLayer) and any other value outside 0 to 255 as
// black.
func ACIColor(i int) Color {
	if i < 0 || i > 255 {
		return Color{}
	}
	return aciPalette[i]
}

func buildACI() [256]Color {
	var p [256]Color
	p[1] = Color{255, 0, 0}
	p[2] = Color{255, 255, 0}
	p[3] = Color{0, 255, 0}
	p[4] = Color{0, 255, 255}
	p[5] = Color{0, 0, 255}
	p[6] = Color{255, 0, 255}
	p[7] = Color{255, 255, 255}
	p[8] = Color{128, 128, 128}
	p[9] = Color{192, 192, 192}
	values := [5]float64{255, 165, 127, 76, 38}
	for i := 10; i < 250; i++ {
		hue := float64(i/10-1) * 15
		v := values[(i%10)/2]
		sat := 1.0
		if i%2 == 1 {
			sat = 0.5
		}
		p[i] = hsv(hue, sat, v)
	}
	grays := [6]uint8{51, 91, 132, 173, 214, 255}
	for i, g := range grays {
		p[250+i] = Color{g, g, g}
	}
	return p
}

// hsv builds a palette colour the way the AutoCAD palette rounds: the
// grey part and the hue ramp are truncated, so index 11 is (255,127,127).
func hsv(h, s, v float64) Color {
	m := math.Floor(v * (1 - s))
	c := v - m
	x := math.Floor(c * (1 - math.Abs(math.Mod(h/60, 2)-1)))
	var r, g, b float64
	switch {
	case h < 60:
		r, g, b = c, x, 0
	case h < 120:
		r, g, b = x, c, 0
	case h < 180:
		r, g, b = 0, c, x
	case h < 240:
		r, g, b = 0, x, c
	case h < 300:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	return Color{uint8(r + m), uint8(g + m), uint8(b + m)}
}

func colorDist(c, q Color) float64 {
	dr, dg, db := float64(c.R)-float64(q.R), float64(c.G)-float64(q.G), float64(c.B)-float64(q.B)
	return 2*dr*dr + 4*dg*dg + 3*db*db // weighted, roughly perceptual
}

// NearestACI returns the colour index, 1 to 255, closest to c by a
// weighted RGB distance (green counts most). Near-black and near-white
// (every channel below 16, or every channel above 240) give 7, which CAD
// programs show in the contrast colour of the background; no other colour
// gives 7. Exact palette colours give their own index, except where the
// palette repeats a colour (10, 20, ... repeat base hues and 255 is
// white) and for palette colours that count as near-black or near-white.
func NearestACI(c Color) int {
	if (c.R < 16 && c.G < 16 && c.B < 16) || (c.R > 240 && c.G > 240 && c.B > 240) {
		return 7
	}
	best, bd := 7, math.MaxFloat64
	for i := 1; i < 256; i++ {
		if i == 7 {
			continue
		}
		if d := colorDist(c, aciPalette[i]); d < bd {
			bd, best = d, i
		}
	}
	return best
}

// BaseACI returns the closest of the nine base colour indexes 1 to 9,
// using the same distance as [NearestACI]. Dark and light colours (every
// channel below 40, or every channel above 215) give 7; no other colour
// gives 7.
func BaseACI(c Color) int {
	if (c.R < 40 && c.G < 40 && c.B < 40) || (c.R > 215 && c.G > 215 && c.B > 215) {
		return 7
	}
	best, bd := 7, math.MaxFloat64
	for i := 1; i <= 9; i++ {
		if i == 7 {
			continue
		}
		if d := colorDist(c, aciPalette[i]); d < bd {
			bd, best = d, i
		}
	}
	return best
}

// IsBlackOrWhite reports whether c is pure black, or has every component
// at least whiteThreshold (clamped to 0..255), so it should be drawn as
// index 7. A whiteThreshold of 0 or less makes every colour count.
func IsBlackOrWhite(c Color, whiteThreshold int) bool {
	if c.R == 0 && c.G == 0 && c.B == 0 {
		return true
	}
	t := uint8(max(0, min(255, whiteThreshold)))
	return c.R >= t && c.G >= t && c.B >= t
}

// Lineweights returns the 24 standard lineweights in 1/100 mm that DXF
// and DWG allow, 0 (0.00 mm) to 211 (2.11 mm), in increasing order. The
// slice is a new copy on every call, which the caller may change.
func Lineweights() []int {
	return []int{0, 5, 9, 13, 15, 18, 20, 25, 30, 35, 40, 50, 53, 60, 70, 80, 90, 100, 106, 120, 140, 158, 200, 211}
}

// NearestLineweight returns the standard lineweight in 1/100 mm nearest to
// a width in millimetres. It never returns 0, which [Style] reads as the
// default weight: widths below 0.07 mm, negative widths and NaN give 5,
// and widths of 2.11 mm or more (+Inf included) give 211.
//
// A width exactly halfway between two standard weights rounds up, to the
// thicker one: 0.07 mm gives 9 and 0.11 mm gives 13. The width is rounded
// to 1e-6 hundredths of a millimetre first, so float error in the input
// (0.07*100 is 7.000000000000001) does not decide the tie.
func NearestLineweight(mm float64) int {
	h := mm * 100
	ws := Lineweights()
	if top := ws[len(ws)-1]; h >= float64(top) {
		// Checked first: far above the table h*1e6 below would overflow.
		return top
	}
	if math.IsNaN(h) {
		return 5
	}
	h = math.Round(h*1e6) / 1e6
	for i := 1; i < len(ws)-1; i++ {
		if mid := float64(ws[i]+ws[i+1]) / 2; h < mid {
			return ws[i]
		}
	}
	return ws[len(ws)-1]
}
