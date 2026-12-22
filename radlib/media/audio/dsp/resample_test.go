package dsp

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/media/audio"
)

// rates are the ratios that the measurements go through. 44101 and
// 192000 to 11025 need a table with interpolation or a very long filter.
var rates = [][2]int{{44100, 48000}, {48000, 44100}, {48000, 96000}, {96000, 44100}, {44100, 44101}, {48000, 8000}, {8000, 48000}, {192000, 11025}}

// The documented quality: a flat pass band, nothing but the tone at the
// output, and nothing from above the lower Nyquist frequency.
func TestResampleQuality(t *testing.T) {
	list := rates
	if testing.Short() {
		list = rates[:5]
	}
	if testutil.RaceEnabled {
		list = [][2]int{rates[0], rates[4]} // one exact, one blended
	}
	for _, q := range []struct {
		q                  Quality
		pass, ripple, stop float64
		noise              float64
	}{
		{QualityBest, 0.91, 0.0002, -120, -128},
		{QualityFast, 0.84, 0.001, -78, -78},
	} {
		for _, c := range list {
			in, out := c[0], c[1]
			low := float64(min(in, out)) / 2
			n := max(in/4, 10*in/out*1024)
			convert := func(f float64) []float32 {
				s := all(t, must(NewResampler(newClip(in, 1, tone(in, 1, n, f, 0.9)), out, &ResamplerOptions{q.q})))
				return s[len(s)/4 : len(s)*3/4]
			}
			for _, part := range []float64{0.001, 0.02, 0.31, 0.6, 0.8, q.pass} {
				f := part * low
				amp, rest := fit(convert(f), f/float64(out))
				// The mean over few periods of a very low tone is not exact.
				if g := db(amp / 0.9); math.Abs(g) > q.ripple {
					t.Errorf("quality %d, %v: %.0f Hz comes out with %.5f dB", q.q, c, f, g)
				}
				if thd := db(rest / (amp / math.Sqrt2)); thd > q.noise {
					t.Errorf("quality %d, %v: %.0f Hz has distortion and noise of %.1f dB", q.q, c, f, thd)
				}
			}
			for _, part := range []float64{1.0001, 1.04, 1.5, 1.99, 3.3} {
				if f := part * low; f < float64(in)/2 {
					if a := db(rms(convert(f)) / (0.9 / math.Sqrt2)); a > q.stop {
						t.Errorf("quality %d, %v: %.0f Hz comes out with %.1f dB", q.q, c, f, a)
					}
				}
			}
		}
	}
}

// The output is the same wave at the right time, without any delay, and
// has the documented length.
func TestResampleTime(t *testing.T) {
	for _, c := range rates {
		in, out := c[0], c[1]
		rng := rand.New(rand.NewPCG(uint64(in), uint64(out)))
		var w, p [10]float64
		for i := range w {
			w[i] = 2 * math.Pi * rng.Float64() * 0.9 * float64(min(in, out)) / 2
			p[i] = 2 * math.Pi * rng.Float64()
		}
		wave := func(at float64) (v float64) {
			for i := range w {
				v += 0.05 * math.Sin(w[i]*at+p[i])
			}
			return v
		}
		s := make([]float32, max(9001, in/8))
		for i := range s {
			s[i] = float32(wave(float64(i) / float64(in)))
		}
		got := all(t, must(NewResampler(newClip(in, 1, s), out, nil)))
		if want := (len(s)*out + in - 1) / in; len(got) != want {
			t.Errorf("%v: %d frames, want %d", c, len(got), want)
		}
		edge := 100 * max(1, out/in)
		sum := 0.0
		for k := edge; k < len(got)-edge; k++ {
			d := float64(got[k]) - wave(float64(k)/float64(out))
			sum += d * d
		}
		if d := db(math.Sqrt(sum/float64(len(got)-2*edge)) / (0.05 * math.Sqrt(5))); d > -120 {
			t.Errorf("%v: %.0f dB away from the wave", c, d)
		}
	}
}

// A single pulse stays symmetric around its place, at the start as well.
func TestResampleImpulse(t *testing.T) {
	s := make([]float32, 400)
	s[0], s[200] = 1, 1
	got := all(t, must(NewResampler(newClip(100, 1, s), 300, nil)))
	for _, at := range []int{0, 600} {
		if top := slices.Max(got[at/2 : at+300]); got[at] != top || math.Abs(float64(top)-0.957) > 0.001 {
			t.Errorf("pulse at %d has %v, the highest is %v", at, got[at], top)
		}
	}
	for k := range 280 {
		if got[600-k] != got[600+k] {
			t.Fatalf("not symmetric: %v and %v at %d", got[600-k], got[600+k], k)
		}
	}
}

func TestResampleConstant(t *testing.T) {
	s := make([]float32, 5000)
	for i := range s {
		s[i] = 0.5
	}
	for _, c := range rates {
		got := all(t, must(NewResampler(newClip(c[0], 1, s), c[1], nil)))
		mid := got[len(got)*2/5 : len(got)*3/5]
		if a, b := slices.Min(mid), slices.Max(mid); c[0] < 96000 && (a < 0.499999 || b > 0.500001) {
			t.Errorf("%v: 0.5 becomes %v to %v", c, a, b)
		}
	}
}

func TestResampleSame(t *testing.T) {
	s := noise(1, 3000, 1.5)
	if got := all(t, must(NewResampler(newClip(48000, 2, s), 48000, nil))); !slices.Equal(got, s) {
		t.Error("equal rates change the samples")
	}
}

// The length for all kinds of rates, among them the extremes.
func TestResampleRates(t *testing.T) {
	if testutil.RaceEnabled {
		t.Skip("one goroutine, and slow with the race detector")
	}
	rng := rand.New(rand.NewPCG(4, 4))
	list := [][2]int{{1, MaxSampleRate}, {1, 768000}, {768000, 100}, {MaxSampleRate, 1000}, {MaxSampleRate - 1, MaxSampleRate}, {MaxSampleRate, MaxSampleRate - 1}, {1, 2}, {2, 1}, {48000, 7}, {65537, 65521}}
	for range 10 {
		list = append(list, [2]int{1 + rng.IntN(768000), 1000 + rng.IntN(767000)})
	}
	for _, c := range list {
		in, out := int64(c[0]), int64(c[1])
		n := max(in/out*50+rng.Int64N(50), 1)
		if out/in > 1000 {
			n = 2
		}
		src := newClip(c[0], 1, noise(1, int(n), 1))
		r := must(NewResampler(src, c[1], &ResamplerOptions{QualityFast}))
		if out/in > 1000 {
			// Millions of frames: look at the first ones only.
			buf := make([]float32, 100)
			for range 100 {
				if n, err := r.ReadFloat32(buf); n != 100 || err != nil {
					t.Fatalf("%v: %d, %v", c, n, err)
				}
			}
			continue
		}
		got := all(t, r)
		if want := (n*out + in - 1) / in; int64(len(got)) != want {
			t.Errorf("%v: %d frames become %d, want %d", c, n, len(got), want)
		}
		if n := len(r.table) + len(r.hist)*len(r.hist[0]); n > maxFloats {
			t.Errorf("%v: %d samples of memory", c, n)
		}
	}
	for _, c := range []struct {
		in, out int
		err     error
	}{
		{768000, 1, ErrTooLarge},
		{48000, 0, ErrFormat},
		{48000, -1, ErrFormat},
		{48000, MaxSampleRate + 1, ErrFormat},
		{48000, math.MaxInt, ErrFormat},
	} {
		if _, err := NewResampler(newClip(c.in, 2, nil), c.out, nil); !errors.Is(err, c.err) {
			t.Errorf("%d to %d: %v", c.in, c.out, err)
		}
	}
	for _, q := range []Quality{-1, QualityFast + 1} {
		if _, err := NewResampler(newClip(48000, 2, nil), 44100, &ResamplerOptions{q}); err == nil {
			t.Errorf("quality %d works", q)
		}
	}
}

// bench reads stereo at 48 kHz and reports how much faster than real time
// it is.
func bench(b *testing.B, make_ func(src audio.Source) (audio.Source, error)) {
	src := &loop{newClip(48000, 2, noise(1, 96000, 0.9))}
	f := must(make_(src))
	buf := make([]float32, 1920)
	n := 0
	b.ReportAllocs()
	for b.Loop() {
		k, err := f.ReadFloat32(buf)
		if err != nil {
			b.Fatal(err)
		}
		n += k
	}
	b.ReportMetric(float64(n)/float64(2*f.Format().SampleRate)/b.Elapsed().Seconds(), "x-realtime")
}

func BenchmarkResampler(b *testing.B) {
	for _, q := range []Quality{QualityBest, QualityFast} {
		for _, rate := range []int{44100, 96000, 48001} {
			b.Run(fmt.Sprintf("quality=%d/to=%d", q, rate), func(b *testing.B) {
				bench(b, func(s audio.Source) (audio.Source, error) {
					return NewResampler(s, rate, &ResamplerOptions{q})
				})
			})
		}
	}
}

func BenchmarkNewResampler(b *testing.B) {
	for _, rate := range []int{44100, 48001} {
		b.Run(fmt.Sprint(rate), func(b *testing.B) {
			for b.Loop() {
				must(NewResampler(newClip(48000, 2, nil), rate, nil))
			}
		})
	}
}
