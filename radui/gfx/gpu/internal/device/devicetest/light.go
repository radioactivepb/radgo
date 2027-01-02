package devicetest

import (
	"encoding/binary"
	"math"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// Floats returns the numbers in the pixels of a texture of RGBA16F.
func Floats(b []byte) []float64 {
	v := make([]float64, len(b)/2)
	for i := range v {
		v[i] = half(binary.LittleEndian.Uint16(b[2*i:]))
	}
	return v
}

func half(h uint16) float64 {
	e, m := int(h>>10&31), float64(h&1023)
	v := math.Ldexp(m, -24)
	if e > 0 {
		v = math.Ldexp(1024+m, e-25)
	}
	if h>>15 != 0 {
		v = -v
	}
	return v
}

// fromPQ returns the light that a screen shows for one of PQ's numbers, in
// cd/m².
func fromPQ(v float64) float64 {
	const m1, m2, c1, c2, c3 = 2610. / 16384, 2523. / 4096 * 128, 3424. / 4096, 2413. / 4096 * 32, 2392. / 4096 * 32
	p := math.Pow(v, 1/m2)
	return 10000 * math.Pow(max(p-c1, 0)/(c2-c3*p), 1/m1)
}

// Shown returns what a system shows for encoded numbers of a pixel: red, green
// and blue in units of bytes, with the curve that the encoding is for.
func Shown(e device.Encoding, v []float64) [3]float64 {
	var rgb [3]float64
	switch e.Output {
	case device.AsIs:
		return [3]float64{255 * v[0], 255 * v[1], 255 * v[2]}
	case device.PQ2020:
		r, g, b := fromPQ(v[0])/203, fromPQ(v[1])/203, fromPQ(v[2])/203
		rgb = [3]float64{
			1.6604910*r - 0.5876411*g - 0.0728499*b,
			-0.1245505*r + 1.1328999*g - 0.0083494*b,
			-0.0181508*r - 0.1005789*g + 1.1187297*b,
		}
	case device.LinearSRGB:
		for i := range rgb {
			rgb[i] = v[i] / float64(e.White)
		}
	}
	for i, x := range rgb {
		if x = max(x, 0); e.Curve == device.SRGB {
			if x <= 0.0031308 {
				x *= 12.92
			} else {
				x = 1.055*math.Pow(x, 1/2.4) - 0.055
			}
		} else {
			x = math.Pow(x, 1/2.2)
		}
		rgb[i] = 255 * x
	}
	return rgb
}
