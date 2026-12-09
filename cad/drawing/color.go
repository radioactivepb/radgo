package drawing

import (
	"image/color"
	"math"
)

// Color is a 24-bit RGB colour. It implements [color.Color] as an opaque
// colour. The zero Color is black.
type Color struct{ R, G, B uint8 }

// RGBA implements [color.Color].
func (c Color) RGBA() (r, g, b, a uint32) {
	return uint32(c.R) * 0x101, uint32(c.G) * 0x101, uint32(c.B) * 0x101, 0xffff
}

// ColorOf converts any colour to a Color, composited over black if it is
// not opaque.
func ColorOf(c color.Color) Color {
	r, g, b, _ := c.RGBA()
	return Color{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}
}

var aciPalette = buildACI()

// ACIColor returns the RGB colour of AutoCAD Color Index i, 0 to 255.
// Index 7, black or white depending on the background, is given as white;
// index 0 (ByBlock) and out of range indexes as black.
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

// NearestACI returns the colour index, 1 to 255, closest to c. Near-black
// and near-white both give 7, which CAD programs show in the contrast
// colour of the background.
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

// BaseACI returns the closest of the nine base colour indexes 1 to 9, with
// dark and light colours giving 7.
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
// index 7.
func IsBlackOrWhite(c Color, whiteThreshold int) bool {
	if c.R == 0 && c.G == 0 && c.B == 0 {
		return true
	}
	t := uint8(max(0, min(255, whiteThreshold)))
	return c.R >= t && c.G >= t && c.B >= t
}

// Lineweights returns the standard lineweights in 1/100 mm that DXF and
// DWG allow, in increasing order. The slice is a new copy.
func Lineweights() []int {
	return []int{0, 5, 9, 13, 15, 18, 20, 25, 30, 35, 40, 50, 53, 60, 70, 80, 90, 100, 106, 120, 140, 158, 200, 211}
}

// NearestLineweight returns the standard lineweight in 1/100 mm nearest to
// a width in millimetres. It never returns 0, which [Style] reads as the
// default weight; widths under 0.025 mm, and NaN, give 5, and widths of
// 2.11 mm or more give 211.
func NearestLineweight(mm float64) int {
	h := mm * 100
	ws := Lineweights()
	if top := ws[len(ws)-1]; h >= float64(top) {
		// Far above the table every distance rounds to the same float,
		// so the search below would keep its first candidate, 5.
		return top
	}
	best, bd := 5, math.MaxFloat64
	for _, w := range ws[1:] {
		if d := math.Abs(float64(w) - h); d < bd {
			bd, best = d, w
		}
	}
	return best
}
