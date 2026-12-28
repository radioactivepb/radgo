package dsp

import (
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"sync/atomic"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// BandType is what a Band of an Equalizer does.
type BandType int

const (
	// Peak raises or lowers the sound around Freq and leaves what is far
	// from it: the bell of a parametric or graphic equalizer.
	Peak BandType = iota
	// LowShelf raises or lowers everything below Freq: a bass control.
	LowShelf
	// HighShelf raises or lowers everything above Freq: a treble control.
	HighShelf
	// LowPass takes away what is above Freq, 12 dB for each octave.
	LowPass
	// HighPass takes away what is below Freq, 12 dB for each octave.
	HighPass
)

// Band is one filter of an Equalizer. A band whose frequency is not below
// half the sample rate does nothing, so the same bands fit any file.
type Band struct {
	// Type is what the band does. The zero value is Peak.
	Type BandType
	// Freq is the frequency in Hz, more than 0: the middle of a Peak, the
	// half way point of a shelf, the -3 dB point of a LowPass or HighPass
	// with the default Q.
	Freq float64
	// Gain is what a Peak or a shelf adds in dB, from -MaxBandGain to
	// MaxBandGain; a band with 0 does nothing and costs nothing. LowPass
	// and HighPass ignore it.
	Gain float64
	// Q says how narrow the band is, from 0.05 to 50; higher is narrower.
	// Zero means 1.414 for a Peak (one octave) and 0.707 for the others
	// (the flattest shape).
	Q float64
}

const (
	// MaxBandGain is the most that a Band can raise or lower, in dB.
	MaxBandGain = 24
	// MaxBands is the most bands an Equalizer takes.
	MaxBands = 64
)

// ErrBand means that a Band cannot be used.
var ErrBand = errors.New("dsp: band not usable")

// GraphicBands returns the ten octave bands of a graphic equalizer, at
// 31.25 Hz to 16 kHz, with the given gains in dB.
func GraphicBands(gains [10]float64) []Band {
	b := make([]Band, len(gains))
	for i, g := range gains {
		b[i] = Band{Freq: 31.25 * float64(int(1)<<i), Gain: g}
	}
	return b
}

// EqualizerOptions are the options of NewEqualizer. A nil
// *EqualizerOptions means the zero value.
type EqualizerOptions struct {
	// Bands are the bands at the start, as for SetBands. None leaves the
	// sound as it is.
	Bands []Band
}

// Equalizer is an audio.Source that changes how loud parts of the spectrum
// of another are: a graphic or parametric equalizer, or bass and treble
// controls. All channels are treated the same.
//
// The bands can change at any time, from any goroutine. The change is
// blended in over 20 ms, so a slider can be dragged while the music plays.
//
// Raised bands can bring the sound above full scale. Put a Gain behind the
// Equalizer, whose limiter takes care of that; a negative gain there (a
// preamp) keeps the limiter from having to work.
//
// While no band does anything the samples pass bit for bit. The time
// needed grows with the number of bands that do something: ten of them on
// 48 kHz stereo take well under 1% of one core of a desktop computer. The
// output has no delay.
//
// Make an Equalizer with NewEqualizer. Use it from one goroutine at a
// time, except for SetBands, Bands and Response, which are safe to call
// from any.
type Equalizer struct {
	in   input
	f    audio.Format
	want atomic.Pointer[eqSetting]

	now, old *eqChain // old is not nil while now is blended in
	nowSet   *eqSetting
	at, fade int       // frames of the blend done, and in all
	tail     []float64 // the last two input frames, newest first
	tmp      []float32 // the old chain's output during a blend
	run      bool      // samples went through since reset
}

// eqSetting is what SetBands stores. It does not change.
type eqSetting struct {
	bands []Band
	coef  []biquad // for the bands that do something
	index []int    // the place in bands of each of coef
}

// biquad is y = b0 x + b1 x1 + b2 x2 - a1 y1 - a2 y2.
type biquad struct{ b0, b1, b2, a1, a2 float64 }

// eqChain is a setting with the past of its filters.
type eqChain struct {
	set   *eqSetting
	state []float64 // x1, x2, y1, y2 for each band of each channel
}

// NewEqualizer returns an Equalizer that reads src. Nil options mean no
// bands. The errors are ErrFormat, ErrTooLarge and ErrBand.
func NewEqualizer(src audio.Source, opt *EqualizerOptions) (*Equalizer, error) {
	f := src.Format()
	if err := checkFormat(f); err != nil {
		return nil, err
	}
	if err := checkSize((4*MaxBands+1)*4+block, f.Channels); err != nil {
		return nil, err
	}
	e := &Equalizer{
		in:   newInput(src, f.Channels),
		f:    f,
		fade: frames(rampMillis, f.SampleRate, 1),
		tail: make([]float64, 2*f.Channels),
	}
	var bands []Band
	if opt != nil {
		bands = opt.Bands
	}
	if err := e.SetBands(bands); err != nil {
		return nil, err
	}
	e.nowSet = e.want.Load()
	e.now = e.newChain(nil, e.nowSet)
	return e, nil
}

// SetBands replaces the bands. They act in the order given. If one of them
// cannot be used, or there are more than MaxBands, the error matches
// ErrBand and nothing changes. The slice is copied. SetBands is safe to
// call from any goroutine.
func (e *Equalizer) SetBands(bands []Band) error {
	if len(bands) > MaxBands {
		return fmt.Errorf("%w: %d bands, more than %d", ErrBand, len(bands), MaxBands)
	}
	s := &eqSetting{bands: slices.Clone(bands)}
	for i, b := range bands {
		c, ok, err := b.coef(float64(e.f.SampleRate))
		if err != nil {
			return fmt.Errorf("%w: band %d: %v", ErrBand, i, err)
		}
		if ok {
			s.coef = append(s.coef, c)
			s.index = append(s.index, i)
		}
	}
	e.want.Store(s)
	return nil
}

// Bands returns a copy of the bands that were set last. It is safe to call
// from any goroutine.
func (e *Equalizer) Bands() []Band { return slices.Clone(e.want.Load().bands) }

// Response returns what the bands that were set last do to a tone of freq
// Hz, in dB, to draw the curve of the equalizer. It is safe to call from
// any goroutine.
func (e *Equalizer) Response(freq float64) float64 {
	w := 2 * math.Pi * freq / float64(e.f.SampleRate)
	c1, s1 := math.Cos(w), math.Sin(w)
	c2, s2 := math.Cos(2*w), math.Sin(2*w)
	db := 0.0
	for _, c := range e.want.Load().coef {
		num := math.Hypot(c.b0+c.b1*c1+c.b2*c2, c.b1*s1+c.b2*s2)
		den := math.Hypot(1+c.a1*c1+c.a2*c2, c.a1*s1+c.a2*s2)
		db += 20 * math.Log10(max(num/den, 1e-12))
	}
	return db
}

// coef returns the filter for b at a sample rate, and false when the band
// does nothing. The formulas are those of Robert Bristow-Johnson's "Audio
// EQ Cookbook" (W3C Working Group Note, 2021).
func (b Band) coef(rate float64) (biquad, bool, error) {
	var none biquad
	switch {
	case b.Type < Peak || b.Type > HighPass:
		return none, false, fmt.Errorf("no type %d", int(b.Type))
	case !(b.Freq > 0) || math.IsInf(b.Freq, 0):
		return none, false, fmt.Errorf("frequency %v", b.Freq)
	case !(b.Q == 0 || b.Q >= 0.05 && b.Q <= 50):
		return none, false, fmt.Errorf("Q %v", b.Q)
	}
	pass := b.Type == LowPass || b.Type == HighPass
	if !pass && !(math.Abs(b.Gain) <= MaxBandGain) {
		return none, false, fmt.Errorf("gain %v dB", b.Gain)
	}
	if !pass && b.Gain == 0 || b.Freq >= rate/2 {
		return none, false, nil
	}
	q := b.Q
	if q == 0 {
		q = math.Sqrt2 / 2
		if b.Type == Peak {
			q = math.Sqrt2
		}
	}
	w := 2 * math.Pi * b.Freq / rate
	cos := math.Cos(w)
	alpha := math.Sin(w) / (2 * q)
	a := math.Pow(10, b.Gain/40)
	var b0, b1, b2, a0, a1, a2 float64
	switch b.Type {
	case Peak:
		b0, b1, b2 = 1+alpha*a, -2*cos, 1-alpha*a
		a0, a1, a2 = 1+alpha/a, -2*cos, 1-alpha/a
	case LowShelf, HighShelf:
		sign := 1.0
		if b.Type == HighShelf {
			sign = -1
		}
		r := 2 * math.Sqrt(a) * alpha
		b0 = a * (a + 1 - sign*(a-1)*cos + r)
		b1 = sign * 2 * a * (a - 1 - sign*(a+1)*cos)
		b2 = a * (a + 1 - sign*(a-1)*cos - r)
		a0 = a + 1 + sign*(a-1)*cos + r
		a1 = sign * -2 * (a - 1 + sign*(a+1)*cos)
		a2 = a + 1 + sign*(a-1)*cos - r
	case LowPass:
		b0, b1, b2 = (1-cos)/2, 1-cos, (1-cos)/2
		a0, a1, a2 = 1+alpha, -2*cos, 1-alpha
	case HighPass:
		b0, b1, b2 = (1+cos)/2, -(1 + cos), (1+cos)/2
		a0, a1, a2 = 1+alpha, -2*cos, 1-alpha
	}
	return biquad{b0 / a0, b1 / a0, b2 / a0, a1 / a0, a2 / a0}, true, nil
}

// newChain returns a chain for s that goes on where from is. A band that
// from does not have starts as if it had done nothing until now.
func (e *Equalizer) newChain(from *eqChain, s *eqSetting) *eqChain {
	ch := e.in.ch
	c := &eqChain{set: s, state: make([]float64, 4*ch*len(s.coef))}
	k := 0 // into from, whose index ascends like that of s
	for i, band := range s.index {
		st := c.state[4*ch*i:][:4*ch]
		if from != nil {
			for k < len(from.set.index) && from.set.index[k] < band {
				k++
			}
			if k < len(from.set.index) && from.set.index[k] == band {
				copy(st, from.state[4*ch*k:][:4*ch])
				continue
			}
		}
		for n := range ch {
			x1, x2 := e.tail[n], e.tail[ch+n]
			st[4*n], st[4*n+1], st[4*n+2], st[4*n+3] = x1, x2, x1, x2
		}
	}
	return c
}

// run filters whole frames of ch channels in place, one band after the
// other.
func (c *eqChain) run(s []float32, ch int) {
	for i := range c.set.coef {
		f := &c.set.coef[i]
		st := c.state[4*ch*i:][:4*ch]
		n := 0
		if ch == 2 {
			stereo(f, st, s)
			n = 2
		}
		for ; n < ch; n++ {
			x1, x2, y1, y2 := st[4*n], st[4*n+1], st[4*n+2], st[4*n+3]
			for k := n; k < len(s); k += ch {
				x := float64(s[k])
				y := f.b0*x + f.b1*x1 + f.b2*x2 - f.a1*y1 - f.a2*y2
				x2, x1, y2, y1 = x1, x, y1, y
				s[k] = float32(y)
			}
			st[4*n], st[4*n+1], st[4*n+2], st[4*n+3] = x1, x2, y1, y2
		}
		// A tail that dies away would end in denormal numbers, which
		// some processors handle very slowly.
		for k, v := range st {
			if v < 1e-20 && v > -1e-20 {
				st[k] = 0
			}
		}
		// Many raised bands could take very loud samples out of the
		// range of float32, so each band keeps to that of the filters.
		clean(s)
	}
}

// stereo is run for two channels at once, which the processor can do
// nearly as fast as one. The state keeps the value before the rounding to
// float32, so low and narrow bands stay exact.
func stereo(f *biquad, st []float64, s []float32) {
	lx1, lx2, ly1, ly2 := st[0], st[1], st[2], st[3]
	rx1, rx2, ry1, ry2 := st[4], st[5], st[6], st[7]
	b0, b1, b2, a1, a2 := f.b0, f.b1, f.b2, f.a1, f.a2
	for k := 0; k+1 < len(s); k += 2 {
		l, r := float64(s[k]), float64(s[k+1])
		yl := b0*l + b1*lx1 + b2*lx2 - a1*ly1 - a2*ly2
		yr := b0*r + b1*rx1 + b2*rx2 - a1*ry1 - a2*ry2
		lx2, lx1, ly2, ly1 = lx1, l, ly1, yl
		rx2, rx1, ry2, ry1 = rx1, r, ry1, yr
		s[k], s[k+1] = float32(yl), float32(yr)
	}
	st[0], st[1], st[2], st[3] = lx1, lx2, ly1, ly2
	st[4], st[5], st[6], st[7] = rx1, rx2, ry1, ry2
}

// Format returns the format of the source.
func (e *Equalizer) Format() audio.Format { return e.f }

// Reset forgets all samples and errors, and calls Reset of the source if it
// has that method. The bands that were set apply at once, without a blend.
func (e *Equalizer) Reset() {
	e.in.reset()
	clear(e.tail)
	e.old, e.at, e.run = nil, 0, false
	e.nowSet = e.want.Load()
	e.now = e.newChain(nil, e.nowSet)
}

// ReadFloat32 implements audio.Source.
func (e *Equalizer) ReadFloat32(dst []float32) (int, error) {
	ch := e.in.ch
	if len(dst) < ch {
		return 0, io.ErrShortBuffer
	}
	n, err := e.in.pass(dst[:min(len(dst)/ch, block)*ch])
	if err != nil {
		return 0, err
	}
	e.apply(dst[:n])
	return n, nil
}

// apply filters whole frames in place, at most block of them.
func (e *Equalizer) apply(s []float32) {
	if len(s) == 0 {
		return
	}
	ch := e.in.ch
	if set := e.want.Load(); e.old == nil && set != e.nowSet {
		next := e.newChain(e.now, set)
		if e.run {
			e.old, e.at = e.now, 0
		}
		e.now, e.nowSet = next, set
	}
	e.run = true

	if e.old == nil {
		e.keep(s)
		e.now.run(s, ch)
		return
	}
	if e.tmp == nil {
		e.tmp = make([]float32, block*ch)
	}
	old := e.tmp[:len(s)]
	copy(old, s)
	e.keep(s)
	e.old.run(old, ch)
	e.now.run(s, ch)
	for i := 0; i < len(s) && e.at < e.fade; i += ch {
		t := float32(e.at) / float32(e.fade)
		for n := range ch {
			s[i+n] = old[i+n] + t*(s[i+n]-old[i+n])
		}
		e.at++
	}
	if e.at == e.fade {
		e.old = nil
	}
}

// keep remembers the last two frames that go into the filters.
func (e *Equalizer) keep(s []float32) {
	ch := e.in.ch
	for n := range ch {
		before := e.tail[n]
		if len(s) >= 2*ch {
			before = float64(s[len(s)-2*ch+n])
		}
		e.tail[n], e.tail[ch+n] = float64(s[len(s)-ch+n]), before
	}
}
