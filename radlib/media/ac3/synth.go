package ac3

import (
	"math"

	"git.radon.win/radon/radgo/radlib/media/internal/mdct"
)

// filterBank turns spectra into samples, clause 6.9.
type filterBank struct {
	long, short *mdct.MDCT
	y           [256]float32
	x           [256]float32
}

func newFilterBank() *filterBank {
	return &filterBank{long: mdct.New(512), short: mdct.New(256)}
}

// window is the rising half of the window of table 6.33, a Kaiser-Bessel
// derived one with alpha 5, times 2.
var window = func() (w [256]float32) {
	bessel := func(x float64) float64 {
		sum, term := 1.0, 1.0
		for k := 1.0; term > 1e-18*sum; k++ {
			term *= x / 2 / k * (x / 2 / k)
			sum += term
		}
		return sum
	}
	var sums [257]float64
	total := 0.0
	for i := range sums {
		p := float64(i)/128 - 1
		total += bessel(5 * math.Pi * math.Sqrt(1-p*p))
		sums[i] = total
	}
	for i := range w {
		w[i] = float32(2 * math.Sqrt(sums[i]/total))
	}
	return
}()

// block sets the 256 samples of out to those of a block and the one before.
// tail is the half of a block that the next one goes into; it mirrors
// itself, so half of it says all.
func (f *filterBank) block(out, coef *[256]float32, tail *[128]float32, short bool, gain float32) {
	if short {
		for i := range 128 {
			f.x[i], f.x[128+i] = coef[2*i], coef[2*i+1]
		}
		f.short.Inverse(f.y[:128], f.x[:128])
		f.short.Inverse(f.y[128:], f.x[128:])
	} else {
		f.long.Inverse(f.y[:], coef[:])
	}
	for i := range tail {
		k := 127 - i
		p, q, up, down := tail[i], f.y[k]*gain, window[i], window[255-i]
		out[i] = q*up - p*down
		out[255-i] = -(q*down + p*up)
		tail[i] = f.y[128+i] * gain
	}
}
