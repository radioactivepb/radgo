package filtergraph

import (
	"math"
	"sync"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// The 8-bit conversion tables between sRGB and linear light, as Chrome
// and resvg use.
var (
	tablesOnce   sync.Once
	toLinearTab  [256]uint8
	toSRGBTab    [256]uint8
	toLinearF    [256]float64 // channel value to linear, 0 to 1
	unpremulTabs [256][256]uint8
)

func tables() {
	tablesOnce.Do(func() {
		for i := range 256 {
			v := float64(i) / 255
			l := srgbToLinear(v)
			toLinearF[i] = l
			toLinearTab[i] = uint8(math.Round(l * 255))
			toSRGBTab[i] = uint8(math.Round(linearToSRGB(v) * 255))
		}
	})
}

func init() {
	for a := 1; a < 256; a++ {
		for c := 0; c <= a; c++ {
			unpremulTabs[a][c] = uint8((c*255 + a/2) / a)
		}
	}
}

func srgbToLinear(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func linearToSRGB(v float64) float64 {
	if v <= 0.0031308 {
		return 12.92 * v
	}
	return 1.055*math.Pow(v, 1/2.4) - 0.055
}

// unpremul returns the non-premultiplied value of channel c at alpha a.
func unpremul(c, a uint8) uint8 {
	if a == 0 {
		return 0
	}
	if c > a {
		c = a
	}
	return unpremulTabs[a][c]
}

// premul multiplies a channel by alpha, rounding.
func premul(c, a uint8) uint8 {
	x := uint32(c)*uint32(a) + 128
	return uint8((x + x>>8) >> 8)
}

// toSpace converts b's pixels to linear light or to sRGB.
func toSpace(b *buffer, linear bool) {
	if b.linear == linear {
		return
	}
	tables()
	tab := &toSRGBTab
	if linear {
		tab = &toLinearTab
	}
	px := b.pix
	for i := 0; i+3 < len(px); i += 4 {
		a := px[i+3]
		if a == 0 {
			continue
		}
		if a == 255 {
			px[i], px[i+1], px[i+2] = tab[px[i]], tab[px[i+1]], tab[px[i+2]]
			continue
		}
		for k := 0; k < 3; k++ {
			px[i+k] = premul(tab[unpremul(px[i+k], a)], a)
		}
	}
	b.linear = linear
}

// colorIn converts a non-premultiplied sRGB colour to the node's colour
// space.
func colorIn(col gfx.Color, linear bool) gfx.Color {
	if !linear {
		return col
	}
	tables()
	return gfx.Color{R: toLinearTab[col.R], G: toLinearTab[col.G], B: toLinearTab[col.B], A: col.A}
}

// premulColor returns a colour's premultiplied B, G, R, A bytes.
func premulColor(col gfx.Color) [4]uint8 {
	return [4]uint8{premul(col.B, col.A), premul(col.G, col.A), premul(col.R, col.A), col.A}
}

// Saturate returns the colour matrix of feColorMatrix type="saturate"
// with value s (0 to 1 desaturates; values above 1 oversaturate).
func Saturate(s float64) ColorMatrix {
	return ColorMatrix{Matrix: [20]float64{
		0.213 + 0.787*s, 0.715 - 0.715*s, 0.072 - 0.072*s, 0, 0,
		0.213 - 0.213*s, 0.715 + 0.285*s, 0.072 - 0.072*s, 0, 0,
		0.213 - 0.213*s, 0.715 - 0.715*s, 0.072 + 0.928*s, 0, 0,
		0, 0, 0, 1, 0,
	}}
}

// HueRotate returns the colour matrix of feColorMatrix type="hueRotate"
// for an angle in degrees.
func HueRotate(deg float64) ColorMatrix {
	r := deg * math.Pi / 180
	c, s := math.Cos(r), math.Sin(r)
	return ColorMatrix{Matrix: [20]float64{
		0.213 + c*0.787 - s*0.213, 0.715 - c*0.715 - s*0.715, 0.072 - c*0.072 + s*0.928, 0, 0,
		0.213 - c*0.213 + s*0.143, 0.715 + c*0.285 + s*0.140, 0.072 - c*0.072 - s*0.283, 0, 0,
		0.213 - c*0.213 - s*0.787, 0.715 - c*0.715 + s*0.715, 0.072 + c*0.928 + s*0.072, 0, 0,
		0, 0, 0, 1, 0,
	}}
}

// LuminanceToAlpha returns the colour matrix of feColorMatrix
// type="luminanceToAlpha".
func LuminanceToAlpha() ColorMatrix {
	return ColorMatrix{Matrix: [20]float64{
		0, 0, 0, 0, 0,
		0, 0, 0, 0, 0,
		0, 0, 0, 0, 0,
		0.2125, 0.7154, 0.0721, 0, 0,
	}}
}
