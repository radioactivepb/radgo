package dsp

import (
	"fmt"
	"io"
	"math"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// Quality chooses between the filters of a Resampler.
type Quality int

const (
	// QualityBest keeps everything up to 91% of the lower of the two
	// Nyquist frequencies (20 kHz at 44.1 kHz) and suppresses what cannot
	// be kept, and all artifacts, by more than 120 dB. It is the default.
	QualityBest Quality = iota
	// QualityFast has a filter a third as long and so needs less time,
	// for when every bit counts, as on a small ARM board. It keeps
	// everything up to 84% (18.5 kHz at 44.1 kHz) and suppresses the rest
	// by more than 78 dB.
	QualityFast
)

// ResamplerOptions are the options of NewResampler. A nil
// *ResamplerOptions means the zero value.
type ResamplerOptions struct {
	// Quality is the filter to use. Zero means QualityBest. NewResampler
	// returns an error for a value that is not one of the constants.
	Quality Quality
}

// The filter is a sinc under a Kaiser window. Its length is counted in
// zero crossings to one side, which are samples at the lower rate, and
// its stop band begins exactly at the lower Nyquist frequency, so
// nothing folds back into the output.
var filters = [...]struct {
	half int     // samples to one side
	att  float64 // stop band attenuation in dB
}{
	QualityBest: {96, 126},
	QualityFast: {32, 81},
}

// blendRows is how finely the filter is tabulated, in rows for one sample
// at the lower rate, when the ratio of the rates needs too many rows for
// a table of its own. Between the rows it is interpolated linearly, with
// an error of about -140 dB.
const blendRows = 2048

// Resampler is an audio.Source that changes the sample rate of another. It
// is a polyphase filter with linear phase. The ratio of the rates is
// exact, so nothing drifts, however long the stream is.
//
// The output has no delay: frame k is the sound at the time
// k/output rate, and there is one frame for every such time before the
// end of the source, so n frames become n*output rate/input rate, rounded
// up. Before its start and after its end the source counts as silent.
//
// A signal near full scale can come out slightly above it, because the
// peaks of a wave lie between its samples; a Gain behind it takes care of
// that. When the two rates are equal, samples pass unchanged.
//
// Make a Resampler with NewResampler, and use it from one goroutine at a
// time.
type Resampler struct {
	in  input
	out audio.Format

	// The output step in input frames is step/den, reduced. The next
	// output frame lies at pos+phase/den.
	step, den  int64
	pos, phase int64

	taps  int       // length of a row, a multiple of 4
	rows  int64     // rows for one input frame
	exact bool      // rows == den, else blend two rows
	table []float32 // rows of taps, and one more when not exact

	hist [][]float32 // for each channel
	base int64       // the input frame at hist[c][0]
	n    int         // frames in hist
	tmp  []float32
}

// NewResampler returns a Resampler that reads src and gives rate frames
// per second, which may be 1 to MaxSampleRate. Nil options mean
// QualityBest.
//
// It fails with ErrFormat if one of the rates is out of range, and with
// ErrTooLarge if the output rate is so much lower than that of the source
// (more than about 14,000 times for stereo) that the filter gets too
// long. An unknown Quality is a mistake in the program; its error matches
// neither of the two.
//
// Every call computes the filter table. On a desktop computer that takes
// about 2 ms between 44.1 and 48 kHz, 25 ms between unrelated rates such
// as 48000 and 48001, and a quarter of that with QualityFast. Keep a
// Resampler for a whole stream, and convert a short sound that is played
// often, such as an effect in a game, once and keep its samples.
func NewResampler(src audio.Source, rate int, opt *ResamplerOptions) (*Resampler, error) {
	f := src.Format()
	if err := checkFormat(f); err != nil {
		return nil, err
	}
	if rate < 1 || rate > MaxSampleRate {
		return nil, fmt.Errorf("%w: sample rate %d", ErrFormat, rate)
	}
	var o ResamplerOptions
	if opt != nil {
		o = *opt
	}
	if o.Quality < 0 || int(o.Quality) >= len(filters) {
		return nil, fmt.Errorf("dsp: no quality %d", o.Quality)
	}
	r := &Resampler{in: newInput(src, f.Channels), out: f}
	r.out.SampleRate = rate
	a, b := int64(f.SampleRate), int64(rate)
	for b != 0 {
		a, b = b, a%b
	}
	r.step, r.den = int64(f.SampleRate)/a, int64(rate)/a
	if r.step == r.den {
		return r, nil
	}

	flt := filters[o.Quality]
	scale := max(1, float64(r.step)/float64(r.den)) // input frames per sample at the lower rate
	half := (int(math.Ceil(float64(flt.half)*scale)) + 1) &^ 1
	r.taps = 2 * half
	r.rows = int64(math.Ceil(blendRows / scale))
	if r.den <= 2*r.rows {
		r.rows, r.exact = r.den, true
	}
	size := r.taps + max(block, r.taps)
	if float64(r.taps)*float64(r.rows+1)+float64(size)*float64(f.Channels) > maxFloats {
		return nil, ErrTooLarge
	}
	r.table = sincTable(r.taps, int(r.rows), scale, float64(flt.half), flt.att)
	r.hist = make([][]float32, f.Channels)
	flat := make([]float32, size*f.Channels)
	for c := range r.hist {
		r.hist[c] = flat[c*size : (c+1)*size : (c+1)*size]
	}
	r.tmp = make([]float32, max(block/2, 1)*f.Channels)
	r.begin()
	return r, nil
}

// sincTable returns rows+1 rows of taps coefficients. Row i is for an
// output frame that lies i/rows behind the input frame at index taps/2-1.
// scale is the length of a sample at the lower rate, half the length of
// the filter to one side in such samples.
func sincTable(taps, rows int, scale, half, att float64) []float32 {
	beta := 0.1102 * (att - 8.7)
	// The transition of a Kaiser window, as a part of the Nyquist
	// frequency. The cutoff is in its middle.
	width := (att - 8) / (2.285 * 2 * half * math.Pi)
	cut := 1 - width/2
	table := make([]float32, (rows+1)*taps)
	row := make([]float64, taps)
	for i := 0; i <= rows; i++ {
		sum := 0.0
		for k := range row {
			x := (float64(k-(taps/2-1)) - float64(i)/float64(rows)) / scale
			row[k] = 0
			if u := x / half; u > -1 && u < 1 {
				v := cut
				if x != 0 {
					v = math.Sin(math.Pi*cut*x) / (math.Pi * x)
				}
				row[k] = v * bessel0(beta*math.Sqrt(1-u*u))
			}
			sum += row[k]
		}
		// Each row adds up to 1, so silence with an offset stays flat.
		for k, v := range row {
			table[i*taps+k] = float32(v / sum)
		}
	}
	return table
}

// bessel0 is the modified Bessel function of order 0.
func bessel0(x float64) float64 {
	sum, t := 1.0, 1.0
	for k := 1.0; t > sum*1e-17; k++ {
		t *= x / (2 * k) * (x / (2 * k))
		sum += t
	}
	return sum
}

// Format returns the format of the source with the new sample rate.
func (r *Resampler) Format() audio.Format { return r.out }

// Reset forgets all samples and errors, and calls Reset of the source if
// it has that method. The next frame of the source is then taken as the
// first of a stream, and the next frame that comes out lies exactly at its
// time.
func (r *Resampler) Reset() {
	r.in.reset()
	r.begin()
}

// begin sets the start of a stream.
func (r *Resampler) begin() {
	r.pos, r.phase = 0, 0
	if r.hist == nil {
		return
	}
	r.n = r.taps/2 - 1 // the silence before the start
	r.base = -int64(r.n)
	for _, h := range r.hist {
		clear(h[:r.n])
	}
}

// ReadFloat32 implements audio.Source.
func (r *Resampler) ReadFloat32(dst []float32) (int, error) {
	if r.hist == nil {
		return r.in.pass(dst)
	}
	ch := r.in.ch
	if len(dst) < ch {
		return 0, io.ErrShortBuffer
	}
	want := len(dst) / ch
	n := 0
	for n < want {
		if len(r.in.marks) > 0 && r.in.marks[0].pos <= r.pos {
			if n > 0 {
				break
			}
			return 0, r.in.due(r.pos)
		}
		if r.in.end != nil && r.pos >= r.in.pos {
			if n > 0 {
				break
			}
			return 0, r.in.end
		}
		if r.pos+int64(r.taps/2) < r.base+int64(r.n) {
			r.frame(dst[n*ch : (n+1)*ch])
			n++
			continue
		}
		if n > 0 {
			break // no read for more than was asked, so a live source is not waited for
		}
		if r.in.full() && r.in.end == nil {
			return 0, r.in.due(math.MaxInt64)
		}
		r.fill()
	}
	return n * ch, nil
}

// fill adds frames to hist, which has too few for the next output frame.
func (r *Resampler) fill() {
	if drop := int(r.pos - int64(r.taps/2-1) - r.base); drop > 0 && cap(r.hist[0])-r.n < len(r.tmp)/r.in.ch {
		drop = min(drop, r.n)
		for _, h := range r.hist {
			copy(h, h[drop:r.n])
		}
		r.n -= drop
		r.base += int64(drop)
	}
	room := min(cap(r.hist[0])-r.n, len(r.tmp)/r.in.ch)
	if r.in.end != nil { // the silence after the end
		for _, h := range r.hist {
			clear(h[r.n : r.n+room])
		}
		r.n += room
		return
	}
	got := r.in.read(r.tmp[:room*r.in.ch])
	for c, h := range r.hist {
		h = h[r.n : r.n+got]
		for i := range h {
			h[i] = r.tmp[i*r.in.ch+c]
		}
	}
	r.n += got
}

// frame computes the frame at pos+phase/den and steps to the next.
func (r *Resampler) frame(dst []float32) {
	at := int(r.pos - int64(r.taps/2-1) - r.base)
	if r.exact {
		row := r.table[int(r.phase)*r.taps:][:r.taps]
		for c, h := range r.hist {
			dst[c] = dot(row, h[at:at+r.taps])
		}
	} else {
		i := r.phase * r.rows
		f := float32(float64(i%r.den) / float64(r.den))
		row := r.table[int(i/r.den)*r.taps:][:2*r.taps]
		for c, h := range r.hist {
			h = h[at : at+r.taps]
			a, b := dot(row[:r.taps], h), dot(row[r.taps:], h)
			dst[c] = a + f*(b-a)
		}
	}
	r.phase += r.step
	r.pos += r.phase / r.den
	r.phase %= r.den
}

// dotGo is dot without the vector instructions of a processor: the sum of
// a[i]*b[i]. The slices have the same length, a multiple of 4.
func dotGo(a, b []float32) float32 {
	var s0, s1, s2, s3 float32
	for len(a) >= 4 && len(b) >= 4 {
		s0 += a[0] * b[0]
		s1 += a[1] * b[1]
		s2 += a[2] * b[2]
		s3 += a[3] * b[3]
		a, b = a[4:], b[4:]
	}
	return s0 + s1 + (s2 + s3)
}
