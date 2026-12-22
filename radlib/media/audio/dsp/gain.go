package dsp

import (
	"io"
	"math"
	"math/bits"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// The limiter looks attackMillis ahead, keeps the volume down for
// holdMillis behind a peak, so that it stays the same from one half wave
// of a deep tone (25 Hz) to the next, and then lets go with the time
// constant releaseMillis.
const (
	attackMillis  = 5
	holdMillis    = 20
	releaseMillis = 100
)

// GainOptions are the options of NewGain. A nil *GainOptions means the
// zero value.
type GainOptions struct {
	// Gain is the gain at the start in dB, as for SetGain. Zero leaves the
	// volume as it is.
	Gain float64

	// NoLimit turns the limiter off. Samples then go over full scale when
	// the gain makes them, which is right when another filter follows that
	// brings them back.
	NoLimit bool
}

// Gain is an audio.Source that changes the volume of another and keeps
// the result within full scale.
//
// Its limiter turns the volume down just before a peak would go over full
// scale, without the distortion of cutting the peak off, and back up in
// the next few tenths of a second; what is left after that cannot be heard
// and is gone after at most 1.7 seconds. All channels are turned down
// together, so the sound stays where it is between the speakers. No sample
// is ever outside -1 to 1. The limiter knows samples, not the wave between
// them: a converter that computes that wave can still go slightly over.
//
// Parts that need no limiting are not touched: at 0 dB their samples come
// out bit for bit, and otherwise they are only multiplied by the gain. So
// a Gain at 0 dB is a plain limiter for sources that may be too loud,
// such as a Mixer or a Resampler.
//
// For its look ahead the limiter reads 5 ms further than it gives, but
// the output has no delay. Without a limiter nothing is read ahead.
//
// Make a Gain with NewGain. Use it from one goroutine at a time, except
// for SetGain and Gain, which are safe to call from any.
type Gain struct {
	in    input
	f     audio.Format
	level level

	lim        *limiter  // nil without a limiter
	buf        []float32 // frames with the gain, not yet limited
	start, end int       // the frames in buf that are waiting
	fed        int       // frames of buf the limiter has seen
	pos        int64     // position of the frame at start
}

// NewGain returns a Gain that reads src. Nil options mean 0 dB with the
// limiter. The errors are ErrFormat and ErrTooLarge.
func NewGain(src audio.Source, opt *GainOptions) (*Gain, error) {
	f := src.Format()
	if err := checkFormat(f); err != nil {
		return nil, err
	}
	var o GainOptions
	if opt != nil {
		o = *opt
	}
	g := &Gain{in: newInput(src, f.Channels), f: f}
	g.level.init(o.Gain, f.SampleRate)
	if !o.NoLimit {
		w := frames(attackMillis, f.SampleRate, 1)
		if err := checkSize(4*w+block, f.Channels); err != nil {
			return nil, err
		}
		g.lim = newLimiter(w, frames(holdMillis, f.SampleRate, 1), frames(releaseMillis, f.SampleRate, 1))
		g.buf = make([]float32, (2*w+block)*f.Channels)
	}
	return g, nil
}

// SetGain sets the gain in dB: 6 is about twice the amplitude, -6 about
// half. math.Inf(-1) is silence. More than MaxGain counts as MaxGain, NaN
// as 0. The change is spread over 20 ms, and starts after what the
// limiter has read ahead. SetGain is safe to call from any goroutine.
func (g *Gain) SetGain(db float64) { g.level.set(db) }

// Gain returns the gain in dB that was set last. It is safe to call from
// any goroutine.
func (g *Gain) Gain() float64 { return g.level.get() }

// Format returns the format of the source.
func (g *Gain) Format() audio.Format { return g.f }

// Reset forgets all samples, errors and earlier peaks, and calls Reset of
// the source if it has that method. A gain that was set applies at once,
// without a ramp.
func (g *Gain) Reset() {
	g.in.reset()
	g.level.reset()
	if g.lim != nil {
		g.lim.reset()
	}
	g.start, g.end, g.fed, g.pos = 0, 0, 0, 0
}

// ReadFloat32 implements audio.Source.
func (g *Gain) ReadFloat32(dst []float32) (int, error) {
	ch := g.in.ch
	if g.lim == nil {
		n, err := g.in.pass(dst)
		g.level.apply(dst[:n], ch)
		clean(dst[:n]) // the gain may have gone over the limit
		return n, err
	}
	if len(dst) < ch {
		return 0, io.ErrShortBuffer
	}
	want := min(len(dst)/ch, block)
	w := g.lim.w
	for {
		if err := g.in.due(g.pos); err != nil {
			return 0, err
		}
		// A frame can go when the limiter has seen the w-1 after it.
		ready := g.end - g.start
		if g.in.end == nil {
			ready -= w - 1
		} else if ready == 0 {
			return 0, g.in.end
		}
		if len(g.in.marks) > 0 {
			ready = int(min(int64(ready), g.in.marks[0].pos-g.pos))
		}
		if ready > 0 {
			n := min(ready, want)
			g.limit(dst[:n*ch])
			return n * ch, nil
		}
		if g.in.full() {
			return 0, g.in.due(math.MaxInt64)
		}
		g.fill(want + w - 1)
	}
}

// fill reads until upto frames wait, or less.
func (g *Gain) fill(upto int) {
	ch := g.in.ch
	if (g.start+upto)*ch > len(g.buf) {
		copy(g.buf, g.buf[g.start*ch:g.end*ch])
		g.end -= g.start
		g.fed -= g.start
		g.start = 0
	}
	s := g.buf[g.end*ch : (g.start+upto)*ch]
	n := g.in.read(s)
	g.level.apply(s[:n*ch], ch)
	g.end += n
}

// limit gives the next frames, for which enough is in buf.
func (g *Gain) limit(dst []float32) {
	ch, w := g.in.ch, g.lim.w
	n := len(dst) / ch
	src := g.buf[g.start*ch : g.end*ch]
	copy(dst, src)
	for i := 0; i < n; {
		// Without a peak in sight there is nothing to do.
		if g.lim.idle() {
			k := min(n-i, 128)
			to := min(g.start+i+k+w-1, g.end)
			if !over(g.buf[g.fed*ch : max(to, g.fed)*ch]) {
				g.lim.skip(max(to-g.fed, 0))
				g.fed = max(to, g.fed)
				i += k
				continue
			}
		}
		for k := min(n-i, 128); k > 0; k-- {
			gain := g.lim.gain()
			for ; g.fed < g.start+i+w; g.fed++ {
				r := int64(unity)
				if g.fed < g.end {
					r = need(g.buf[g.fed*ch : (g.fed+1)*ch])
				}
				gain = g.lim.feed(r)
			}
			if gain != 1 {
				for c, v := range dst[i*ch : (i+1)*ch] {
					// max and min only for the rounding: gain is low enough.
					dst[i*ch+c] = float32(max(-1, min(1, float64(v)*gain)))
				}
			}
			i++
		}
	}
	g.start += n
	g.pos += int64(n)
	g.fed = max(g.fed, g.start)
}

// over says whether s has a sample outside full scale.
func over(s []float32) bool {
	for _, v := range s {
		if v > 1 || v < -1 {
			return true
		}
	}
	return false
}

// unity is a gain of 1 in the limiter. Integers make its sums exact, so
// it comes back to a gain of exactly 1, and does so the same everywhere.
const unity = 1 << 40

// least is the smallest reduction the limiter keeps up. Below it a sample
// changes by its last bit at most, so the release ends there.
const least = unity >> 24

// need returns the highest gain that keeps the frame within full scale.
func need(frame []float32) int64 {
	var top float32
	for _, v := range frame {
		top = max(top, v, -v)
	}
	if top <= 1 {
		return unity
	}
	return int64(unity / float64(top))
}

// limiter turns the gains that single frames need into a smooth one. The
// lowest gain from hold frames back to w-1 ahead goes through a slow
// release and then through a mean over the last w. Every value in that
// mean has seen the frame that it is for, so the result is never higher
// than what the frame needs.
type limiter struct {
	w    int
	keep uint64 // part of the reduction left after one frame, times 2^64

	t    int64 // frames fed
	low  []peak
	head int // of the queue in low, which is a ring
	n    int // its length
	down int64
	past []int64 // ring of w gains after the release
	sum  int64   // of past
}

// peak is a frame that needs a gain below 1.
type peak struct{ at, gain int64 }

func newLimiter(w, hold, release int) *limiter {
	l := &limiter{
		w:    w,
		keep: uint64(math.Exp(-1/float64(release)) * (1 << 63) * 2),
		low:  make([]peak, w+hold),
		past: make([]int64, w),
	}
	l.reset()
	return l
}

func (l *limiter) reset() {
	l.t, l.head, l.n, l.down = 0, 0, 0, 0
	for i := range l.past {
		l.past[i] = unity
	}
	l.sum = int64(l.w) * unity
}

// idle says that the gain is 1 and stays so while no frame needs less.
func (l *limiter) idle() bool {
	return l.n == 0 && l.down == 0 && l.sum == int64(l.w)*unity
}

// skip is feed(unity) n times when idle.
func (l *limiter) skip(n int) { l.t += int64(n) }

// gain returns the gain that feed returned last.
func (l *limiter) gain() float64 { return float64(l.sum) / float64(int64(l.w)*unity) }

// feed takes the gain that the next frame needs and returns the gain for
// the frame w-1 before it.
func (l *limiter) feed(need int64) float64 {
	// low has the gains in the window that no later one is below, so its
	// first is the lowest.
	size := len(l.low)
	if l.n > 0 && l.low[l.head].at <= l.t-int64(size) {
		l.head++
		if l.head == size {
			l.head = 0
		}
		l.n--
	}
	if need < unity {
		for l.n > 0 && l.low[(l.head+l.n-1)%size].gain >= need {
			l.n--
		}
		l.low[(l.head+l.n)%size] = peak{l.t, need}
		l.n++
	}
	hi, _ := bits.Mul64(uint64(l.down), l.keep)
	l.down = int64(hi)
	if l.down < least {
		l.down = 0
	}
	if l.n > 0 {
		l.down = max(l.down, unity-l.low[l.head].gain)
	}
	i := l.t % int64(l.w)
	l.sum += unity - l.down - l.past[i]
	l.past[i] = unity - l.down
	l.t++
	return l.gain()
}
