package dsp

import (
	"fmt"
	"io"
	"math"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// RemixOptions are the options of NewRemix. A nil *RemixOptions means the
// zero value.
type RemixOptions struct {
	// Matrix gives the factors instead of the standard ones: output
	// channel i is the sum of Matrix[i][j] times input channel j. It has
	// a row for every output channel and a column for every input channel.
	// The factors are from -1e6 to 1e6 (120 dB); others are refused with
	// ErrFormat. It is used as it is, without the reduction that KeepLevel
	// turns off. It is copied. Nil means the standard factors.
	Matrix [][]float64

	// KeepLevel leaves the front channels at the level they have in the
	// source. The sum with the others can then go over full scale, by up
	// to 8 dB for 5.1 to stereo; put a Gain behind the Remix, whose
	// limiter handles that. By default all factors are reduced together
	// until full scale in every input channel gives at most full scale.
	KeepLevel bool
}

// Remix is an audio.Source that maps the channels of another to a
// different set of speakers.
//
// A speaker that both sides have keeps its channel. One that only the
// output has stays silent: stereo to 5.1 plays from the two front
// speakers. One that only the source has goes to its neighbours, with the
// factors of ITU-R BS.775 where that has some: centre to front left and
// right at 0.7071 (-3 dB) each, a surround or back channel to the front
// channel of its side at 0.7071, and left and right to a centre at 0.7071
// each. Surround channels go to back speakers, and back channels to
// surround speakers, where there are some. Height channels go to the
// speaker below at 0.7071. The low frequency channel is left out when
// the output has none, as is usual: it only adds effects that the other
// channels do not depend on, and overloads small speakers.
//
// After that all factors are divided by the largest sum of a row, if that
// is over 1, so that the result cannot clip. 5.1 to stereo then has the
// factors 0.4142 for the front and 0.2929 for centre and surround, and
// stereo to mono is the mean of both. See RemixOptions.KeepLevel.
//
// Mono to anything with a front pair but no centre is a copy to both at
// full level, since that is one signal and not a sum.
//
// A source with 1 to 8 channels and Layout 0 is taken to have
// audio.DefaultLayout. For more channels without a layout there are no
// standard factors; use RemixOptions.Matrix.
//
// When nothing changes, samples pass as they are. Make a Remix with
// NewRemix, and use it from one goroutine at a time.
type Remix struct {
	in   input
	out  audio.Format
	same bool
	rows [][]term // for each output channel
	tmp  []float32
}

// term is one input channel in an output channel.
type term struct {
	from   int
	factor float64
}

// NewRemix returns a Remix that reads src and gives the channels of
// layout to, such as audio.Stereo. Nil options mean the standard
// factors, reduced so that nothing clips.
//
// Without a Matrix, to must have a front centre or both front left and
// right (or be the layout of the source), and the source a known layout;
// other cases are ErrFormat. With a Matrix, to must have as many speakers
// as the Matrix has rows, or be 0 for channels without positions.
func NewRemix(src audio.Source, to audio.Layout, opt *RemixOptions) (*Remix, error) {
	f := src.Format()
	if err := checkFormat(f); err != nil {
		return nil, err
	}
	var o RemixOptions
	if opt != nil {
		o = *opt
	}
	r := &Remix{in: newInput(src, f.Channels), out: f}
	r.out.Layout = to
	r.out.Channels = to.Channels()
	m := o.Matrix
	if m != nil {
		if to == 0 {
			r.out.Channels = len(m)
		}
		if err := checkMatrix(m, r.out.Channels, f.Channels); err != nil {
			return nil, err
		}
	} else {
		from := f.Layout
		if from == 0 {
			from = audio.DefaultLayout(f.Channels)
		}
		if from == 0 {
			return nil, fmt.Errorf("%w: no layout for %d channels", ErrFormat, f.Channels)
		}
		if from == to {
			r.same = true
			return r, nil
		}
		if to&audio.FrontCenter == 0 && to&audio.Stereo != audio.Stereo {
			return nil, fmt.Errorf("%w: output layout %#x has no front speakers", ErrFormat, uint32(to))
		}
		m = matrix(from, to, !o.KeepLevel)
	}
	if err := checkSize(block, max(f.Channels, r.out.Channels)); err != nil {
		return nil, err
	}
	r.tmp = make([]float32, block*f.Channels)
	r.rows = make([][]term, len(m))
	for i, row := range m {
		for j, v := range row {
			if v != 0 {
				r.rows[i] = append(r.rows[i], term{j, v})
			}
		}
	}
	return r, nil
}

// maxFactor is the largest factor of a Matrix. Sums of samples times such
// factors are always finite.
const maxFactor = 1e6

func checkMatrix(m [][]float64, out, in int) error {
	if len(m) == 0 || len(m) != out {
		return fmt.Errorf("%w: a matrix of %d rows for %d channels", ErrFormat, len(m), out)
	}
	for _, row := range m {
		if len(row) != in {
			return fmt.Errorf("%w: a matrix row of %d factors for %d channels", ErrFormat, len(row), in)
		}
		for _, v := range row {
			if !(math.Abs(v) <= maxFactor) { // NaN too
				return fmt.Errorf("%w: a matrix factor of %v", ErrFormat, v)
			}
		}
	}
	return nil
}

// route is one way to play a speaker that the output does not have: on
// all speakers of to, with one factor.
type route struct {
	to     audio.Layout
	factor float64
}

const (
	backs = audio.BackLeft | audio.BackRight
	sides = audio.SideLeft | audio.SideRight
)

// routes returns the ways for the channel of speaker s, best first; the
// first whose speakers all exist is taken. The last ones always do. from
// is the layout of the source.
func routes(s, from audio.Layout) []route {
	const h = 0.5
	const r = math.Sqrt2 / 2
	// Behind the listener: the other pair when it is free, else shared.
	behind := func(own, other, front audio.Layout) []route {
		if from&other != 0 {
			return []route{{audio.BackCenter, r}, {other, r}, {front, r}, {audio.FrontCenter, h}}
		}
		return []route{{other, 1}, {audio.BackCenter, r}, {front, r}, {audio.FrontCenter, h}}
	}
	switch s {
	case audio.FrontLeft, audio.FrontRight:
		return []route{{audio.FrontCenter, r}}
	case audio.FrontCenter:
		if from == audio.Mono {
			return []route{{audio.Stereo, 1}}
		}
		return []route{{audio.Stereo, r}}
	case audio.BackLeft:
		return behind(s, audio.SideLeft, audio.FrontLeft)
	case audio.BackRight:
		return behind(s, audio.SideRight, audio.FrontRight)
	case audio.SideLeft:
		return behind(s, audio.BackLeft, audio.FrontLeft)
	case audio.SideRight:
		return behind(s, audio.BackRight, audio.FrontRight)
	case audio.FrontLeftOfCenter:
		return []route{{audio.FrontLeft, 1}, {audio.FrontCenter, r}}
	case audio.FrontRightOfCenter:
		return []route{{audio.FrontRight, 1}, {audio.FrontCenter, r}}
	case audio.BackCenter:
		return []route{{backs, r}, {sides, r}, {audio.Stereo, h}, {audio.FrontCenter, h}}
	case audio.TopFrontLeft:
		return []route{{audio.FrontLeft, r}, {audio.FrontCenter, h}}
	case audio.TopFrontRight:
		return []route{{audio.FrontRight, r}, {audio.FrontCenter, h}}
	case audio.TopCenter, audio.TopFrontCenter:
		return []route{{audio.FrontCenter, r}, {audio.Stereo, h}}
	case audio.TopBackLeft:
		return []route{{audio.BackLeft, r}, {audio.SideLeft, r}, {audio.FrontLeft, h}, {audio.FrontCenter, h * r}}
	case audio.TopBackRight:
		return []route{{audio.BackRight, r}, {audio.SideRight, r}, {audio.FrontRight, h}, {audio.FrontCenter, h * r}}
	case audio.TopBackCenter:
		return []route{{audio.BackCenter, r}, {backs, h}, {sides, h}, {audio.Stereo, h * r}, {audio.FrontCenter, h * r}}
	}
	return nil // LowFrequency, and positions that have no name
}

// matrix returns the factors from one layout to another, a row for each
// output channel.
func matrix(from, to audio.Layout, reduce bool) [][]float64 {
	m := make([][]float64, to.Channels())
	for i := range m {
		m[i] = make([]float64, from.Channels())
	}
	col := 0
	for s := audio.Layout(1); s != 0; s <<= 1 {
		if from&s == 0 {
			continue
		}
		ways := routes(s, from)
		if to&s != 0 {
			ways = []route{{s, 1}}
		}
		for _, w := range ways {
			if w.to&^to != 0 {
				continue
			}
			for t := audio.Layout(1); t != 0; t <<= 1 {
				if w.to&t != 0 {
					m[(to & (t - 1)).Channels()][col] = w.factor
				}
			}
			break
		}
		col++
	}
	if !reduce {
		return m
	}
	top := 1.0
	for _, row := range m {
		sum := 0.0
		for _, v := range row {
			sum += v
		}
		top = max(top, sum)
	}
	for _, row := range m {
		for i := range row {
			row[i] /= top
		}
	}
	return m
}

// Format returns the format of the source with the new channels.
func (r *Remix) Format() audio.Format { return r.out }

// Reset forgets an error, so that reads go on after the source was moved,
// and calls Reset of the source if it has that method. A Remix keeps no
// samples.
func (r *Remix) Reset() { r.in.reset() }

// ReadFloat32 implements audio.Source.
func (r *Remix) ReadFloat32(dst []float32) (int, error) {
	if r.same {
		return r.in.pass(dst)
	}
	ch := r.out.Channels
	if len(dst) < ch {
		return 0, io.ErrShortBuffer
	}
	n, err := r.in.pass(r.tmp[:min(len(dst)/ch, block)*r.in.ch])
	if err != nil {
		return 0, err
	}
	src := r.tmp[:n]
	n /= r.in.ch
	for i, row := range r.rows {
		mix(dst[i:], ch, src, r.in.ch, row, n)
	}
	return n * ch, nil
}

// mix computes one output channel. The sum is made in float64, so that
// factors that add up to 1 cannot give more than full scale.
func mix(dst []float32, dstStep int, src []float32, srcStep int, row []term, n int) {
	if len(row) == 1 {
		from, f := row[0].from, row[0].factor
		for i := range n {
			dst[i*dstStep] = finite(float64(src[i*srcStep+from]) * f)
		}
		return
	}
	for i := range n {
		frame := src[i*srcStep : (i+1)*srcStep]
		sum := 0.0
		for _, t := range row {
			sum += float64(frame[t.from]) * t.factor
		}
		dst[i*dstStep] = finite(sum)
	}
}

// finite limits v as clean does. It is not NaN (see maxFactor), but a
// Matrix may have large factors.
func finite(v float64) float32 {
	return float32(max(-maxSample, min(maxSample, v)))
}
