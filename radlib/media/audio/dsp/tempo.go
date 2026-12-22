package dsp

import (
	"io"
	"math"
	"sync/atomic"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// The speeds that Tempo can play at.
const (
	MinSpeed = 0.5
	MaxSpeed = 3.0
)

const (
	coarseRate = 8000 // the rate at which joins are looked for first
	farLoss    = 0.5  // see scan
)

// Tempo is an audio.Source that plays another faster or slower without a
// change of pitch, as podcast and lesson players do. The speed can change
// at any time.
//
// It cuts the source into pieces of 9 to 43 ms, leaves some out or
// repeats some, and joins them where the waves fit best (WSOLA). That is
// made for speech and works for most music between about 0.75x and 1.5x;
// further away sharp attacks, such as drums, may double or vanish. The
// joins are the same in all channels, so the stereo image stays. Tones
// from 40 Hz up keep their level and their pitch.
//
// At a speed of 1 every sample passes unchanged. At any other speed the
// output can go over full scale, up to 1.42 times (3 dB), because pieces
// that are not alike, as in noise or dense music, are joined at constant
// power. Put a Gain behind it, whose limiter takes care of that.
//
// The output begins with the first frame of the source and ends with its
// last. At a constant speed n frames become n/speed, within 15 ms, and
// frame k is the sound at speed*k in the source, within 50 ms. Nothing
// adds up, however long the stream is. At sample rates below 1 kHz,
// where pieces have their smallest size, the two bounds are 15 and 50
// frames instead.
//
// Make a Tempo with NewTempo. Use it from one goroutine at a time, except
// for SetSpeed, Speed and SourceFrames, which are safe to call from any.
type Tempo struct {
	in    input
	f     audio.Format
	speed atomic.Uint64 // Float64bits
	shown atomic.Int64  // for SourceFrames

	fade int // frames that joined pieces overlap
	seek int // how far a piece may be from where it should be
	most int // the longest piece

	buf  []float32
	base int64 // source position of buf[0]
	n    int   // frames in buf

	// The piece that is being given.
	at    float64 // its place in the source by the speed alone
	rate  float64 // source frames for one frame of it
	from  int64   // where it begins
	size  int
	off   int // frames given
	join  int // its first frames are in cross
	cross []float32
	last  bool // the source ends with it

	next  int64 // the frame that would follow the last piece
	begun bool  // there was a piece

	coarse int // see search
	sums   []float64
	small  []float32
}

// TempoOptions are the options of NewTempo. A nil *TempoOptions means the
// zero value.
type TempoOptions struct {
	// Speed is the speed at the start, as for SetSpeed, except that zero
	// means 1, the speed of the source.
	Speed float64
}

// NewTempo returns a Tempo that reads src. Nil options mean a speed of 1;
// SetSpeed changes it. The errors are ErrFormat and ErrTooLarge.
func NewTempo(src audio.Source, opt *TempoOptions) (*Tempo, error) {
	f := src.Format()
	if err := checkFormat(f); err != nil {
		return nil, err
	}
	t := &Tempo{
		in:   newInput(src, f.Channels),
		f:    f,
		fade: frames(10, f.SampleRate, 4),
		seek: frames(15, f.SampleRate, 6),

		coarse: max(1, f.SampleRate/coarseRate),
	}
	t.most = t.length(MinSpeed)
	size := t.ahead() + t.behind() + 2*t.most + max(block, t.most)
	if err := checkSize(size+t.fade+2*t.seek, f.Channels); err != nil {
		return nil, err
	}
	t.buf = make([]float32, size*f.Channels)
	t.cross = make([]float32, t.fade*f.Channels)
	t.sums = make([]float64, t.fade+2*t.seek+2)
	if t.coarse > 1 {
		t.small = make([]float32, 2*(t.fade+t.seek)/t.coarse*f.Channels)
	}
	if opt != nil && opt.Speed != 0 {
		t.SetSpeed(opt.Speed)
	} else {
		t.SetSpeed(1)
	}
	return t, nil
}

// length returns the length of a piece: long ones have fewer joins, but
// leave out or repeat more at each.
func (t *Tempo) length(speed float64) int {
	return frames(30/(0.2+speed), t.f.SampleRate, 16)
}

// ahead is how many frames from where a piece should begin must be there
// to choose it: the piece with the join behind it, and at least all that
// the piece stands for, so that a source that ends there is noticed.
func (t *Tempo) ahead() int {
	return max(t.seek+t.most+t.fade+t.length(MaxSpeed), MaxSpeed*t.length(MaxSpeed))
}

// behind is how many frames before that may still be used.
func (t *Tempo) behind() int { return t.seek + 2*t.most + t.fade }

// SetSpeed sets the speed: 2 plays twice as fast. Speeds outside MinSpeed
// to MaxSpeed count as the nearest of the two, NaN as 1. The change comes
// with the next piece, at most 43 ms later. SetSpeed is safe to call from
// any goroutine.
func (t *Tempo) SetSpeed(speed float64) {
	if speed != speed {
		speed = 1
	}
	t.speed.Store(math.Float64bits(max(MinSpeed, min(MaxSpeed, speed))))
}

// Speed returns the speed in use, which is the one that was set last. It
// is safe to call from any goroutine.
func (t *Tempo) Speed() float64 { return math.Float64frombits(t.speed.Load()) }

// SourceFrames returns the position in the source of the next frame that
// ReadFloat32 will return, in frames from where the source was at the
// start or at the last Reset. At the end it is the length of the source.
// The position in the output does not tell this once the speed has
// changed. It never goes back except by Reset, and is right within 50 ms.
// It is safe to call from any goroutine.
//
// What is heard is a little behind that, by the sound that the player has
// queued: subtract its length times Speed. With a sound.Stream of
// sys/sound at the sample rate of the Tempo that is
//
//	heard := tempo.SourceFrames() - int64(float64(stream.Queued())*tempo.Speed())
//
// and when a Resampler lies between, Queued has to be converted to the
// rate of the Tempo first. A sound.Player queues about as much as its
// Latency option says, 100 ms if that is not set. After a seek add the
// frame that the decoder was moved to.
func (t *Tempo) SourceFrames() int64 { return t.shown.Load() }

// Format returns the format of the source.
func (t *Tempo) Format() audio.Format { return t.f }

// Reset forgets all samples and errors, and calls Reset of the source if
// it has that method. SourceFrames begins at 0 again.
func (t *Tempo) Reset() {
	t.in.reset()
	t.shown.Store(0)
	t.base, t.n = 0, 0
	t.at, t.rate, t.from, t.size, t.off, t.join = 0, 0, 0, 0, 0, 0
	t.last, t.next, t.begun = false, 0, false
}

// place returns where in the source the frame at off should come from.
func (t *Tempo) place() float64 { return t.at + t.rate*float64(t.off) }

// ReadFloat32 implements audio.Source.
func (t *Tempo) ReadFloat32(dst []float32) (int, error) {
	ch := t.in.ch
	if len(dst) < ch {
		return 0, io.ErrShortBuffer
	}
	for {
		here := int64(t.place())
		if t.last && t.off == t.size {
			here = t.in.pos
		}
		if err := t.in.due(here); err != nil {
			return 0, err
		}
		if t.off < t.size {
			n := min(t.size-t.off, len(dst)/ch)
			if len(t.in.marks) > 0 {
				n = min(n, t.until(t.in.marks[0].pos))
			}
			n = t.give(dst[:n*ch])
			return n * ch, nil
		}
		if t.last {
			return 0, t.in.end
		}
		// The next piece.
		at := t.place()
		switch need := int64(at) + int64(t.ahead()); {
		case t.in.pos > need || t.in.end != nil:
			t.at, t.off, t.size = at, 0, 0
			t.plan(t.in.pos <= need)
		case t.in.full():
			return 0, t.in.due(math.MaxInt64)
		default:
			t.fill(at)
		}
	}
}

// until returns how many frames of the piece come before the source
// position pos, which place has not reached. The result does not depend
// on how much of the piece was given, whatever the rounding.
func (t *Tempo) until(pos int64) int {
	n := int(min((float64(pos)-t.at)/t.rate, float64(t.size)))
	for n > t.off+1 && t.at+t.rate*float64(n-1) >= float64(pos) {
		n--
	}
	for n < t.size && t.at+t.rate*float64(n) < float64(pos) {
		n++
	}
	return n - t.off
}

// give copies the next frames of the piece.
func (t *Tempo) give(dst []float32) int {
	ch := t.in.ch
	var s []float32
	if t.off < t.join {
		s = t.cross[t.off*ch : t.join*ch]
	} else {
		s = t.buf[(t.from-t.base+int64(t.off))*int64(ch):]
	}
	n := copy(dst, s) / ch
	t.off += n
	pos := int64(t.place())
	if t.off == t.size && t.last {
		pos = t.in.pos
	}
	t.shown.Store(max(min(pos, t.in.pos), t.shown.Load()))
	return n
}

// fill reads more frames, for a piece whose place is at.
func (t *Tempo) fill(at float64) {
	ch := t.in.ch
	if room := len(t.buf)/ch - t.n; room < block {
		low := min(t.next, int64(at)-int64(t.behind()))
		if drop := int(low - t.base); drop > 0 {
			copy(t.buf, t.buf[drop*ch:t.n*ch])
			t.n -= drop
			t.base = low
		}
	}
	to := min(t.n+block, len(t.buf)/ch)
	t.n += t.in.read(t.buf[t.n*ch : to*ch])
}

// plan chooses the next piece, whose place is t.at. ending says that the
// source ends in the part that can be seen; the last pieces are then laid
// out so that they end with it.
func (t *Tempo) plan(ending bool) {
	speed := t.Speed()
	size := t.length(speed)
	total := t.in.pos
	seek, fade := int64(t.seek), int64(t.fade)
	at := int64(math.Round(t.at))
	t.rate = speed

	if speed == 1 {
		t.from, t.size, t.join = t.next, size, 0
		if rest := total - t.next; ending && rest <= int64(size) {
			t.finish(total)
		}
		t.begun, t.next = true, t.from+int64(t.size)
		return
	}

	if ending {
		// So much output is left. Each piece but the last leaves fade
		// frames for the join behind it.
		left := max(0, (float64(total)-t.at)/speed)
		begin := total - int64(math.Round(left)) // of a last piece
		if t.begun && left <= float64(size) || !t.begun && abs(begin) <= seek {
			switch {
			case !t.begun || abs(t.next-begin) <= seek:
				t.from, t.join = t.next, 0
			default:
				t.join = int(min(fade, total-t.next))
				// The very last frame is not part of the join.
				t.search(begin-seek, min(begin+seek, total-int64(t.join)-1), begin)
			}
			t.finish(total)
			return
		}
		size = max(1, int(left/max(2, math.Ceil(left/float64(size)))))
	}

	// Inside a piece the sound runs at its own speed, so it is right in
	// the middle of the piece and off to both sides by the least.
	at += int64(math.Round((speed - 1) * float64(size) / 2))
	low, high := at-seek, at+seek
	if ending {
		if !t.begun {
			size = max(1, min(size, int(total-fade)))
		}
		high = min(high, total-fade-int64(size))
		low = min(low, high-seek)
	}
	if !t.begun || abs(t.next-at) <= seek/10 && t.next >= low && t.next <= high {
		t.from, t.join = t.next, 0
	} else {
		t.join = int(min(fade, int64(size)))
		if ending {
			t.join = int(min(int64(t.join), total-t.next))
		}
		t.search(low, high, at)
	}
	t.size = size
	t.begun, t.next = true, t.from+int64(t.size)
	if ending && t.next >= total {
		t.finish(total)
	}
}

// finish makes the piece the last: it runs to the end of the source.
func (t *Tempo) finish(total int64) {
	t.size = int(total - t.from)
	t.last = true
	if t.size > 0 {
		t.rate = max(0, float64(total)-t.at) / float64(t.size)
	}
	if t.rate == 0 {
		t.rate = 1
	}
}

func abs(v int64) int64 { return max(v, -v) }

// search finds the place from low to high where the source is most like
// what would follow the last piece, sets from to it, and makes the join.
// Places far from mid must be more like it to be taken.
func (t *Tempo) search(low, high, mid int64) {
	ch := t.in.ch
	low = max(low, t.base)
	high = max(high, low)
	want := t.frames(t.next, t.join)
	area := t.frames(low, int(high-low)+t.join)
	center := float64(mid - low)

	// At high rates look first at every coarse-th place, with samples
	// that are means of so many, and then closely around the best.
	first, last := 0, int(high-low)
	if d := t.coarse; d > 1 && t.join >= 8*d {
		a := shrink(t.small, want, ch, d)
		b := shrink(t.small[a:], area, ch, d)
		at, _ := t.scan(t.small[:a], t.small[a:a+b], center/float64(d), float64(t.seek)/float64(d))
		first = min(max(0, (at-1)*d), last)
		last = min(last, (at+1)*d)
	}
	far := float64(t.seek)
	if last-first < int(high-low) {
		far = 0
	}
	best, like := t.scan(want, area[first*ch:(last+t.join)*ch], center-float64(first), far)
	best += first
	t.from = low + int64(best)
	t.cut(want, area[best*ch:(best+t.join)*ch], like)
}

// shrink puts the means of d frames each into dst and returns how many
// samples these are.
func shrink(dst, src []float32, ch, d int) int {
	n := len(src) / ch / d
	for i := range n {
		for c := range ch {
			var sum float32
			for k := range d {
				sum += src[(i*d+k)*ch+c]
			}
			dst[i*ch+c] = sum / float32(d)
		}
	}
	return n * ch
}

// scan returns the frame of area at which it is most like want, and how
// much that is, 0 to 1.
//
// With far above 0 a place counts less the farther it is from center, by
// farLoss at a distance of far. Only places that are more like want than
// the ones beside them then compete. Otherwise the best place would lie
// a little on the near side of the best fit, at every join again, which
// changes the pitch of deep tones.
//
// When nothing is like want, the place is the one nearest to center.
func (t *Tempo) scan(want, area []float32, center, far float64) (best int, like float64) {
	ch := t.in.ch
	n := len(want) / ch
	last := len(area)/ch - n
	near := max(0, min(last, int(math.Round(center))))
	energy := float64(dot1(want, want))
	if energy == 0 {
		return near, 0
	}
	// The energy of the frames before each place.
	sums := t.sums[:len(area)/ch+1]
	total := 0.0
	sums[0] = 0
	for i := range len(area) / ch {
		for _, v := range area[i*ch : (i+1)*ch] {
			total += float64(v) * float64(v)
		}
		sums[i+1] = total
	}
	fit := func(i int) float64 {
		c := float64(dot1(want, area[i*ch:(i+n)*ch]))
		e := sums[i+n] - sums[i]
		if c <= 0 || e <= 0 {
			return 0
		}
		return min(1, c/math.Sqrt(e*energy))
	}
	best = near
	top, peak, peakLike := 0.0, -1, 0.0
	before, v := 0.0, fit(0)
	for i := range last + 1 {
		after := 0.0
		if i < last {
			after = fit(i + 1)
		}
		if v > like {
			best, like = i, v
		}
		if far > 0 && i > 0 && i < last && v >= before && v > after {
			off := (float64(i) - center) / far
			if w := v / (1 + farLoss*off*off); w > top {
				peak, peakLike, top = i, v, w
			}
		}
		before, v = v, after
	}
	if peak >= 0 {
		return peak, peakLike
	}
	return best, like
}

// frames returns n frames of the source from pos.
func (t *Tempo) frames(pos int64, n int) []float32 {
	i := int(pos-t.base) * t.in.ch
	return t.buf[i : i+n*t.in.ch]
}

// cut fades from a to b into cross. like is how similar they are. Similar
// waves add up, so the factors have to add up to 1; for unrelated ones
// that would leave a hole of 3 dB, so they get higher ones.
func (t *Tempo) cut(a, b []float32, like float64) {
	ch := t.in.ch
	for i := range t.join {
		in := 0.5 - 0.5*math.Cos(math.Pi*(float64(i)+0.5)/float64(t.join))
		out := 1 - in
		g := 1 / math.Sqrt(1-2*in*out*(1-like))
		x, y := float32(out*g), float32(in*g)
		for c := i * ch; c < (i+1)*ch; c++ {
			t.cross[c] = a[c]*x + b[c]*y
		}
	}
}

// dot1 is dot for any length.
func dot1(a, b []float32) float32 {
	n := len(a) &^ 3
	s := dot(a[:n], b[:n])
	for i := n; i < len(a); i++ {
		s += a[i] * b[i]
	}
	return s
}
