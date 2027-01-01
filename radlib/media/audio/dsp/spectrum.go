package dsp

import (
	"fmt"
	"math"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// The sizes that a Spectrum can have.
const (
	MinSpectrumSize = 64
	MaxSpectrumSize = 1 << 16
)

// SpectrumOptions are the options of NewSpectrum. A nil *SpectrumOptions
// means the zero value.
type SpectrumOptions struct {
	// Size is how many frames one analysis looks at, a power of two from
	// MinSpectrumSize to MaxSpectrumSize. A large one tells low tones
	// apart better, a small one follows the music more closely. Zero means
	// about 85 ms: 4096 at 44.1 and 48 kHz.
	Size int
	// Low and High are the ends of what Bands shows, in Hz. Zero means 20
	// and 20000. High is brought down to half the sample rate.
	Low, High float64
}

// Spectrum tells how loud the sound is at each frequency, for the bars of a
// visualizer and other displays. It is a fast Fourier transform under a
// Hann window.
//
// Its methods take interleaved samples of the format given to NewSpectrum,
// usually a window from a Tap, and look at the last Size frames of them; if
// there are fewer, silence is taken to come before. Nothing is held between
// calls. A smooth display lets its bars fall slowly, as in the example of
// Levels.
//
// The channels count by their power, so two that are out of phase do not
// cancel. With more than two channels, the first, third and so on are added
// up into a left one and the others into a right one.
//
// One call for 4096 frames takes well under 0.2 ms on a desktop computer.
//
// Make a Spectrum with NewSpectrum, and use it from one goroutine at a
// time.
type Spectrum struct {
	ch, rate  int
	low, high float64
	fft       *fft
	window    []float64
	re, im    []float64
	power     []float64 // of each bin, the mean of the channels
}

// NewSpectrum returns a Spectrum for sound of format f, of which
// SampleRate and Channels count. It fails with ErrFormat for a format or
// options that cannot be used, and with ErrTooLarge.
func NewSpectrum(f audio.Format, opt *SpectrumOptions) (*Spectrum, error) {
	if err := checkFormat(f); err != nil {
		return nil, err
	}
	if err := checkSize(1, f.Channels); err != nil {
		return nil, err
	}
	var o SpectrumOptions
	if opt != nil {
		o = *opt
	}
	n := o.Size
	if n == 0 {
		for n = MinSpectrumSize; n < MaxSpectrumSize && float64(n)*1.5 < 0.085*float64(f.SampleRate); {
			n *= 2
		}
	}
	if n < MinSpectrumSize || n > MaxSpectrumSize || n&(n-1) != 0 {
		return nil, fmt.Errorf("%w: a spectrum of %d frames", ErrFormat, n)
	}
	if o.Low == 0 {
		o.Low = 20
	}
	if o.High == 0 {
		o.High = 20000
	}
	o.High = min(o.High, float64(f.SampleRate)/2)
	if !(o.Low > 0 && o.Low < o.High) {
		return nil, fmt.Errorf("%w: a spectrum from %v to %v Hz at %d Hz", ErrFormat, o.Low, o.High, f.SampleRate)
	}
	s := &Spectrum{
		ch: f.Channels, rate: f.SampleRate, low: o.Low, high: o.High,
		fft:    newFFT(n),
		window: make([]float64, n),
		re:     make([]float64, n),
		im:     make([]float64, n),
		power:  make([]float64, n/2+1),
	}
	for i := range s.window {
		s.window[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(n))
	}
	return s, nil
}

// Size returns how many frames one analysis looks at.
func (s *Spectrum) Size() int { return s.fft.n }

// Bins fills dst with the level at evenly spaced frequencies, in dB
// relative to a sine at full scale, not below Floor: dst[i] is at i times
// the sample rate divided by Size, in Hz. There are Size/2+1 of them; a
// shorter dst gets the lowest, and what a longer one has over is left.
func (s *Spectrum) Bins(dst, samples []float32) {
	s.measure(samples)
	n := float64(s.fft.n)
	for i := range min(len(dst), len(s.power)) {
		scale := 16 / (n * n)
		if i == 0 || i == s.fft.n/2 {
			scale /= 4
		}
		dst[i] = decibels(s.power[i] * scale)
	}
}

// Bands fills dst with the levels of len(dst) bands, each the same number
// of octaves wide, from Low to High of the options: the bars of a
// visualizer, 10 to 100 of them. A level is what all the sound in the band
// adds up to, in dB relative to a sine at full scale, not below Floor. So
// a tone at full scale gives 0 in its band, however wide the bands are.
func (s *Spectrum) Bands(dst, samples []float32) {
	s.measure(samples)
	n := float64(s.fft.n)
	scale := 32 / (3 * n * n) // the window spreads a tone over 1.5 bins
	per := n / float64(s.rate)
	lo := s.low * per
	for i := range dst {
		_, high := s.Band(i, len(dst))
		hi := high * per
		sum := 0.0
		// Bin k stands for k-0.5 to k+0.5; it counts by how much of
		// that lies in the band.
		for k := int(lo + 0.5); k < len(s.power) && float64(k)-0.5 < hi; k++ {
			part := min(hi, float64(k)+0.5) - max(lo, float64(k)-0.5)
			sum += s.power[k] * part
		}
		dst[i] = decibels(sum * scale)
		lo = hi
	}
}

// Band returns the range in Hz of band i of the count that Bands was given,
// to label a display.
func (s *Spectrum) Band(i, count int) (low, high float64) {
	ratio := s.high / s.low
	return s.low * math.Pow(ratio, float64(i)/float64(count)), s.low * math.Pow(ratio, float64(i+1)/float64(count))
}

// measure sets power from the last frames of samples.
func (s *Spectrum) measure(samples []float32) {
	n, ch := s.fft.n, s.ch
	frames := len(samples) / ch
	use := min(frames, n)
	samples = samples[(frames-use)*ch : frames*ch]
	clear(s.re[:n-use])
	clear(s.im[:n-use])
	// The left channels go in as the real part and the right ones as
	// the imaginary part: one transform then does for both.
	for i := range use {
		frame := samples[i*ch : (i+1)*ch]
		var l, r float64
		if ch == 1 {
			l = sample(frame[0])
			r = l
		} else {
			for c := 0; c < ch; c += 2 {
				l += sample(frame[c])
			}
			for c := 1; c < ch; c += 2 {
				r += sample(frame[c])
			}
		}
		at := n - use + i
		w := s.window[at]
		s.re[at], s.im[at] = l*w, r*w
	}
	s.fft.transform(s.re, s.im)
	// |L[k]|^2 + |R[k]|^2 is half of |Z[k]|^2 + |Z[n-k]|^2.
	for k := range s.power {
		m := (n - k) & (n - 1)
		s.power[k] = (s.re[k]*s.re[k] + s.im[k]*s.im[k] + s.re[m]*s.re[m] + s.im[m]*s.im[m]) / 4
	}
}

// sample is v as measure counts it: what is not a number or beyond all
// sound is silence.
func sample(v float32) float64 {
	if v >= -maxSample && v <= maxSample {
		return float64(v)
	}
	return 0
}
