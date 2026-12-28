package dsp

import (
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
)

// clip is a Source over samples in memory, with faults.
type clip struct {
	f   audio.Format
	s   []float32
	pos int         // in samples
	max int         // frames for each read at most, 0 for all
	rng *rand.Rand  // random read sizes when not nil
	bad map[int]int // damages in front of a frame
	end error       // instead of io.EOF
}

func newClip(rate, ch int, s []float32) *clip {
	return &clip{f: audio.Format{SampleRate: rate, Channels: ch}, s: s}
}

func (c *clip) Format() audio.Format { return c.f }

// damageAt is an error that matches audio.ErrDamaged and says where it was.
type damageAt int

func (d damageAt) Error() string        { return fmt.Sprintf("damage at %d", int(d)) }
func (d damageAt) Is(target error) bool { return target == audio.ErrDamaged }

func (c *clip) ReadFloat32(dst []float32) (int, error) {
	ch := c.f.Channels
	if len(dst) < ch {
		return 0, io.ErrShortBuffer
	}
	at := c.pos / ch
	if c.bad[at] > 0 {
		c.bad[at]--
		return 0, damageAt(at)
	}
	if c.pos == len(c.s) {
		if c.end != nil {
			return 0, c.end
		}
		return 0, io.EOF
	}
	n := min(len(dst)/ch, len(c.s)/ch-at)
	if c.max > 0 {
		n = min(n, c.max)
	}
	if c.rng != nil {
		n = 1 + c.rng.IntN(n)
	}
	for p := range c.bad {
		if p > at && c.bad[p] > 0 {
			n = min(n, p-at)
		}
	}
	copy(dst, c.s[c.pos:c.pos+n*ch])
	c.pos += n * ch
	return n * ch, nil
}

// event is an error that came after n samples.
type event struct {
	n   int
	err error
}

// drain reads src to its end with reads of size samples, or of random
// sizes when rng is not nil, and checks the rules of audio.Source.
func drain(t testing.TB, src audio.Source, size int, rng *rand.Rand) ([]float32, []event) {
	t.Helper()
	ch := src.Format().Channels
	size = max(size, ch)
	var out []float32
	var events []event
	buf := make([]float32, size+1)
	const guard = 12345
	for {
		k := size
		if rng != nil {
			k = rng.IntN(size + 1)
		}
		buf[k] = guard
		n, err := src.ReadFloat32(buf[:k])
		if buf[k] != guard {
			t.Fatal("wrote behind dst")
		}
		if n < 0 || n > k || n%ch != 0 || (n == 0) != (err != nil) {
			t.Fatalf("read of %d gave %d and %v", k, n, err)
		}
		if k < ch {
			if err != io.ErrShortBuffer {
				t.Fatalf("short read gave %v", err)
			}
			continue
		}
		out = append(out, buf[:n]...)
		if err != nil {
			events = append(events, event{len(out), err})
			if !errors.Is(err, audio.ErrDamaged) {
				for range 3 {
					if n, again := src.ReadFloat32(buf[:size]); n != 0 || again != err {
						t.Fatalf("after %v: %d, %v", err, n, again)
					}
				}
				return out, events
			}
		}
	}
}

// all is drain for a source without faults.
func all(t testing.TB, src audio.Source) []float32 {
	t.Helper()
	out, events := drain(t, src, 4096*src.Format().Channels, nil)
	if len(events) != 1 || events[0].err != io.EOF {
		t.Fatalf("events %v", events)
	}
	return out
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// tone returns frames of a sine in every channel, each at another phase.
func tone(rate, ch, n int, freq, amp float64) []float32 {
	s := make([]float32, n*ch)
	for i := range s {
		s[i] = float32(amp * math.Sin(2*math.Pi*freq*float64(i/ch)/float64(rate)+float64(i%ch)))
	}
	return s
}

func noise(seed uint64, n int, amp float64) []float32 {
	rng := rand.New(rand.NewPCG(seed, 1))
	s := make([]float32, n)
	for i := range s {
		s[i] = float32(amp * (2*rng.Float64() - 1))
	}
	return s
}

func db(ratio float64) float64 { return 20 * math.Log10(ratio) }

// fit finds the amplitude of a sine of freq (as a part of the sample rate)
// in s, and the root mean square of what is left without it and without
// the mean.
func fit(s []float32, freq float64) (amp, rest float64) {
	// Least squares for a*sin + b*cos + c.
	var m [3][4]float64
	base := func(i int) [3]float64 {
		sin, cos := math.Sincos(2 * math.Pi * math.Mod(freq*float64(i), 1))
		return [3]float64{sin, cos, 1}
	}
	for i, v := range s {
		b := base(i)
		for j := range 3 {
			for k := range 3 {
				m[j][k] += b[j] * b[k]
			}
			m[j][3] += b[j] * float64(v)
		}
	}
	for j := range 3 {
		for k := range 3 {
			if k != j {
				q := m[k][j] / m[j][j]
				for l := range 4 {
					m[k][l] -= q * m[j][l]
				}
			}
		}
	}
	a, b, c := m[0][3]/m[0][0], m[1][3]/m[1][1], m[2][3]/m[2][2]
	for i, v := range s {
		x := base(i)
		d := float64(v) - a*x[0] - b*x[1] - c
		rest += d * d
	}
	return math.Hypot(a, b), math.Sqrt(rest / float64(len(s)))
}

func rms(s []float32) float64 {
	sum := 0.0
	for _, v := range s {
		sum += float64(v) * float64(v)
	}
	return math.Sqrt(sum / float64(len(s)))
}

// chains are the filters that the tests of the common rules go through.
// Each works for any format.
var chains = []struct {
	name string
	make func(src audio.Source) (audio.Source, error)
}{
	{"resample up", func(s audio.Source) (audio.Source, error) {
		return NewResampler(s, s.Format().SampleRate*3/2, &ResamplerOptions{QualityFast})
	}},
	{"resample down", func(s audio.Source) (audio.Source, error) {
		return NewResampler(s, s.Format().SampleRate/5, nil)
	}},
	{"resample blend", func(s audio.Source) (audio.Source, error) {
		return NewResampler(s, s.Format().SampleRate-1, &ResamplerOptions{QualityFast})
	}},
	{"resample same", func(s audio.Source) (audio.Source, error) {
		return NewResampler(s, s.Format().SampleRate, nil)
	}},
	{"remix", func(s audio.Source) (audio.Source, error) { return NewRemix(s, audio.Surround51, nil) }},
	{"remix same", func(s audio.Source) (audio.Source, error) {
		return NewRemix(s, audio.DefaultLayout(s.Format().Channels), nil)
	}},
	{"gain", func(s audio.Source) (audio.Source, error) { return NewGain(s, &GainOptions{Gain: 9}) }},
	{"gain plain", func(s audio.Source) (audio.Source, error) {
		return NewGain(s, &GainOptions{Gain: 9, NoLimit: true})
	}},
	{"tempo 0.7", func(s audio.Source) (audio.Source, error) { return NewTempo(s, &TempoOptions{0.7}) }},
	{"tempo 1", func(s audio.Source) (audio.Source, error) { return NewTempo(s, &TempoOptions{1}) }},
	{"tempo 2.2", func(s audio.Source) (audio.Source, error) { return NewTempo(s, &TempoOptions{2.2}) }},
	{"equalizer", func(s audio.Source) (audio.Source, error) {
		return NewEqualizer(s, &EqualizerOptions{GraphicBands([10]float64{6, 4, 2, 0, -2, -4, 0, 3, 5, 6})})
	}},
	{"equalizer flat", func(s audio.Source) (audio.Source, error) { return NewEqualizer(s, nil) }},
	{"tap", func(s audio.Source) (audio.Source, error) { return NewTap(s, nil) }},
	{"mixer", func(s audio.Source) (audio.Source, error) {
		m, err := NewMixer(s.Format())
		if err == nil {
			_, err = m.Add(s, &InputOptions{-3})
			m.Finish()
		}
		return m, err
	}},
	{"chain", func(s audio.Source) (audio.Source, error) {
		t, err := NewTempo(s, &TempoOptions{1.3})
		if err != nil {
			return nil, err
		}
		r, err := NewResampler(t, 11025, &ResamplerOptions{QualityFast})
		if err != nil {
			return nil, err
		}
		return NewGain(r, &GainOptions{Gain: 3})
	}},
}

// The size of reads, by the caller and from the source, must not change
// anything.
func TestReadSizes(t *testing.T) {
	const rate = 8000
	for _, c := range chains {
		for ch := 1; ch <= 2; ch++ {
			s := noise(7, rate*ch, 0.9)
			want := all(t, must(c.make(newClip(rate, ch, s))))
			if len(want) == 0 {
				t.Fatalf("%s: no output", c.name)
			}
			for seed := range uint64(4) {
				rng := rand.New(rand.NewPCG(seed, 9))
				src := newClip(rate, ch, s)
				src.rng = rng
				got, events := drain(t, must(c.make(src)), []int{1, 7, 500, 9000}[seed]+ch, rng)
				if !slices.Equal(got, want) || len(events) != 1 {
					t.Errorf("%s, %d channels, seed %d: other output (%d and %d samples)", c.name, ch, seed, len(got), len(want))
				}
			}
		}
	}
}

// Damage comes through once and at its place, and the samples are those
// of the stream without it.
func TestErrors(t *testing.T) {
	const rate, n = 8000, 8000
	broken := errors.New("broken")
	s := noise(3, n*2, 0.5)
	for _, c := range chains {
		want := all(t, must(c.make(newClip(rate, 2, s))))
		for _, size := range []int{2, 101, 5000} {
			src := newClip(rate, 2, s)
			src.bad = map[int]int{0: 1, 1: 1, 700: 2, 701: 1, 4000: 1, n - 1: 1, n: 2}
			src.end = broken
			filter := must(c.make(src))
			got, events := drain(t, filter, size, nil)
			if !slices.Equal(got, want) {
				t.Errorf("%s: other samples with damage", c.name)
			}
			var at []int
			for _, e := range events[:len(events)-1] {
				d, ok := e.err.(damageAt)
				if !ok {
					t.Fatalf("%s: %v", c.name, e.err)
				}
				at = append(at, int(d))
				// The place in the output, at the scale of the source.
				f := filter.Format()
				place := float64(e.n/f.Channels) * n / float64(len(want)/f.Channels)
				if math.Abs(place-float64(d)) > 0.016*rate {
					t.Errorf("%s: %v came at %v", c.name, d, place)
				}
			}
			if !slices.Equal(at, []int{0, 1, 700, 700, 701, 4000, n - 1, n, n}) {
				t.Errorf("%s: damages %v", c.name, at)
			}
			// A mixer outlives its inputs.
			end := broken
			if c.name == "mixer" {
				end = io.EOF
			}
			if last := events[len(events)-1]; last.err != end || last.n != len(want) {
				t.Errorf("%s: end %v", c.name, last)
			}
		}
	}
}

// More damages in one place than a filter remembers are all passed on.
func TestManyDamages(t *testing.T) {
	s := noise(3, 4000, 0.5)
	for _, c := range chains {
		src := newClip(8000, 1, s)
		src.bad = map[int]int{100: 1000, 101: 50, 4000: 70}
		got, events := drain(t, must(c.make(src)), 100, nil)
		if want := all(t, must(c.make(newClip(8000, 1, s)))); !slices.Equal(got, want) {
			t.Errorf("%s: other samples", c.name)
		}
		if len(events) != 1121 {
			t.Errorf("%s: %d errors, want 1121", c.name, len(events))
		}
	}
}

// reset is what all filters have.
type reset interface {
	audio.Source
	Reset()
}

// After a Reset a filter gives what a new one gives.
func TestReset(t *testing.T) {
	const rate = 8000
	s := noise(5, 2*rate, 1)
	for _, c := range chains[:len(chains)-1] {
		want := all(t, must(c.make(newClip(rate, 1, s))))
		src := newClip(rate, 1, s)
		src.bad = map[int]int{2000: 1}
		f := must(c.make(src)).(reset)
		for _, read := range []int{0, 1, 1000, 3000, 1 << 20} {
			for read > 0 {
				n, err := f.ReadFloat32(make([]float32, max(read, 6)))
				if read -= max(n, 1); err == io.EOF {
					break
				}
			}
			if c.name == "mixer" && read > 0 {
				continue // its input is gone
			}
			src.pos, src.bad[2000] = 0, 0
			f.Reset()
			if got := all(t, f); !slices.Equal(got, want) {
				t.Errorf("%s: other output after Reset", c.name)
			}
			if c.name == "mixer" {
				break
			}
			src.pos, src.bad[2000] = 0, 1
			f.Reset()
		}
	}
}

// own is a filter as somebody else may write it. It counts its Resets.
type own struct {
	audio.Source
	resets int
}

func (o *own) Reset() {
	o.resets++
	if r, ok := o.Source.(reset); ok {
		r.Reset()
	}
}

// After a seek one Reset, of the last filter, is enough.
func TestResetChain(t *testing.T) {
	const rate = 8000
	src := newClip(rate, 2, noise(5, 2*2*rate, 1))
	mid := &own{}
	tempo := (*Tempo)(nil)
	build := func() reset {
		tempo = must(NewTempo(must(NewRemix(src, audio.Mono, nil)), &TempoOptions{1.7}))
		mid.Source = must(NewGain(tempo, &GainOptions{Gain: 12}))
		return must(NewGain(must(NewResampler(mid, 11025, &ResamplerOptions{QualityFast})), nil))
	}
	const seek = 5000
	src.pos = seek * 2
	want := all(t, build())
	src.pos = 0
	f := build()
	for i := range 3 {
		if mid.resets != i {
			t.Fatalf("%d resets, want %d: a constructor must not reset its source", mid.resets, i)
		}
		if n, err := audio.ReadFull(f, make([]float32, 3000)); n != 3000 {
			t.Fatal(n, err)
		}
		src.pos = seek * 2
		f.Reset()
		if tempo.SourceFrames() != 0 {
			t.Error("the Tempo was not reset")
		}
		if got := all(t, f); !slices.Equal(got, want) { // to the end, so an error is forgotten too
			t.Errorf("round %d: other output after a seek", i)
		}
		src.pos = 0
		f.Reset()
		mid.resets--
	}

	// Filters that pass samples through do it too, but not a mixer.
	in := &own{Source: newClip(rate, 1, nil)}
	must(NewResampler(in, rate, nil)).Reset()
	must(NewRemix(in, audio.Mono, nil)).Reset()
	must(NewGain(in, &GainOptions{NoLimit: true})).Reset()
	if in.resets != 3 {
		t.Errorf("%d resets, want 3", in.resets)
	}
	m := must(NewMixer(mono(rate)))
	must(m.Add(in, nil))
	must(NewGain(m, nil)).Reset()
	if in.resets != 3 {
		t.Error("a mixer resets its inputs")
	}
}

// NaN, infinities and huge values leave nothing behind.
func TestHostileSamples(t *testing.T) {
	const rate = 8000
	seconds := 6
	if testutil.RaceEnabled {
		seconds = 3
	}
	nan, inf := float32(math.NaN()), float32(math.Inf(1))
	for _, c := range chains {
		s := tone(rate, 2, seconds*rate, 440, 0.4)
		clean := all(t, must(c.make(newClip(rate, 2, s))))
		for i, v := range []float32{nan, inf, -inf, math.MaxFloat32, -math.MaxFloat32, nan, inf, inf, 1e20, -1e10} {
			for k := range 50 {
				s[rate+i+k*31] = v
			}
		}
		f := must(c.make(newClip(rate, 2, s)))
		got := all(t, f)
		if len(got) != len(clean) {
			// The pieces of Tempo may differ, within its tolerance.
			if d := math.Abs(float64(len(got) - len(clean))); d > 0.032*float64(f.Format().SampleRate*2) {
				t.Fatalf("%s: %d samples, want %d", c.name, len(got), len(clean))
			}
		}
		for i, v := range got {
			if v != v || v > 2*maxSample || v < -2*maxSample {
				t.Fatalf("%s: sample %d is %v", c.name, i, v)
			}
		}
		tail := len(got) / 4
		a, b := rms(got[len(got)-tail:]), rms(clean[len(clean)-tail:])
		if math.Abs(a/b-1) > 1e-3 {
			t.Errorf("%s: level %v behind the bad samples, want %v", c.name, a, b)
		}
		if _, ok := f.(*Tempo); !ok && c.name != "chain" && !slices.Equal(got[len(got)-tail:], clean[len(clean)-tail:]) {
			t.Errorf("%s: other samples behind the bad ones", c.name)
		}
	}
}

// Sources that break the rules end in an error, not in a loop or a panic.
func TestBrokenSources(t *testing.T) {
	for _, r := range []struct {
		name string
		read func(dst []float32) (int, error)
		want error
	}{
		{"nothing", func([]float32) (int, error) { return 0, nil }, io.ErrNoProgress},
		{"negative", func([]float32) (int, error) { return -1, nil }, errCount},
		{"too many", func(dst []float32) (int, error) { return len(dst) + 2, nil }, errCount},
		{"half frame", func([]float32) (int, error) { return 1, nil }, errCount},
		{"with error", func(dst []float32) (int, error) { return 2, io.EOF }, io.EOF},
	} {
		for _, c := range chains {
			f := must(c.make(broken{r.read}))
			_, events := drain(t, f, 1000, nil)
			want := r.want
			if c.name == "mixer" {
				want = io.EOF
			}
			if len(events) != 1 || events[0].err != want {
				t.Errorf("%s, %s: %v", r.name, c.name, events)
			}
		}
	}
}

type broken struct {
	read func([]float32) (int, error)
}

func (broken) Format() audio.Format { return audio.Format{SampleRate: 8000, Channels: 2} }

func (b broken) ReadFloat32(dst []float32) (int, error) { return b.read(dst) }

func TestEmpty(t *testing.T) {
	for _, c := range chains {
		for n := range 4 {
			got := all(t, must(c.make(newClip(8000, 1, noise(1, n, 0.1)))))
			if (len(got) == 0) != (n == 0) {
				t.Errorf("%s: %d frames give %d samples", c.name, n, len(got))
			}
		}
	}
}

func TestAllocs(t *testing.T) {
	if testutil.RaceEnabled {
		t.Skip("the race detector changes allocations")
	}
	for _, c := range chains {
		f := must(c.make(&loop{newClip(48000, 2, noise(1, 9600, 1))}))
		buf := make([]float32, 960)
		read := func() {
			if _, err := audio.ReadFull(f, buf); err != nil {
				t.Fatal(err)
			}
		}
		for range 50 {
			read()
		}
		if n := testing.AllocsPerRun(100, read); n != 0 {
			t.Errorf("%s: %v allocations", c.name, n)
		}
	}
}

// loop repeats a clip without end.
type loop struct{ *clip }

func (l *loop) ReadFloat32(dst []float32) (int, error) {
	if l.pos == len(l.s) {
		l.pos = 0
	}
	return l.clip.ReadFloat32(dst)
}

func TestFormats(t *testing.T) {
	if !errors.Is(ErrTooLarge, media.ErrTooLarge) {
		t.Error("ErrTooLarge does not match media.ErrTooLarge")
	}
	f := audio.Format{SampleRate: 44100, Channels: 2, Layout: audio.Stereo, BitsPerSample: 24, Float: true}
	for _, c := range chains[:len(chains)-1] {
		src := newClip(0, 0, nil)
		src.f = f
		g := must(c.make(src)).Format()
		if g.BitsPerSample != 24 || !g.Float || g.Channels != g.Layout.Channels() {
			t.Errorf("%s: format %+v", c.name, g)
		}
		for _, bad := range []audio.Format{
			{Channels: 1},
			{SampleRate: -5, Channels: 1},
			{SampleRate: MaxSampleRate + 1, Channels: 1},
			{SampleRate: math.MaxInt, Channels: 1},
			{SampleRate: 8000},
			{SampleRate: 8000, Channels: -1},
			{SampleRate: 8000, Channels: 2, Layout: audio.Mono},
		} {
			src.f = bad
			if _, err := c.make(src); !errors.Is(err, ErrFormat) {
				t.Errorf("%s: %+v gives %v", c.name, bad, err)
			}
		}
		src.f = audio.Format{SampleRate: 8000, Channels: math.MaxInt32}
		if _, err := c.make(src); err == nil && c.name != "resample same" && c.name != "gain plain" {
			t.Errorf("%s: 2^31 channels are fine", c.name)
		}
	}
}

func FuzzReadSizes(f *testing.F) {
	for i := range chains {
		f.Add(uint8(i), uint8(1), uint16(3000), uint64(1), []byte{1, 200, 3})
		f.Add(uint8(i), uint8(2), uint16(37), uint64(2), []byte{255, 0, 0})
	}
	f.Add(uint8(8), uint8(38), uint16(116), uint64(65), []byte("0")) // damage exactly on an output frame
	f.Fuzz(func(t *testing.T, which, channels uint8, n uint16, seed uint64, bad []byte) {
		c := chains[int(which)%len(chains)]
		ch := 1 + int(channels)%3
		rng := rand.New(rand.NewPCG(seed, 0))
		s := make([]float32, int(n)%5000*ch)
		for i := range s {
			s[i] = float32(rng.NormFloat64())
			if len(bad) > 0 && rng.IntN(100) == 0 {
				// Any bit pattern.
				b := uint32(bad[i%len(bad)])
				s[i] = math.Float32frombits(b<<24 | b<<16 | rng.Uint32()&0xffff)
			}
		}
		one := newClip(1000+int(seed%7000), ch, s)
		one.bad = map[int]int{}
		two := newClip(one.f.SampleRate, ch, s)
		two.bad = map[int]int{}
		for _, b := range bad {
			at := int(b) * (len(s)/ch + 1) / 256
			one.bad[at]++
			two.bad[at]++
		}
		two.rng = rng
		src, err := c.make(one)
		if err != nil {
			t.Skip(err)
		}
		want, wantEvents := drain(t, src, 1<<14, nil)
		got, events := drain(t, must(c.make(two)), 1+rng.IntN(3000), rng)
		if !slices.Equal(got, want) {
			t.Fatalf("%s: read sizes change the output", c.name)
		}
		if len(bad) <= maxMarks && !slices.Equal(events, wantEvents) {
			t.Fatalf("%s: read sizes change the errors: %v, %v", c.name, events, wantEvents)
		}
	})
}
