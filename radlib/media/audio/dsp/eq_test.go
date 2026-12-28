package dsp

import (
	"errors"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

func equalize(t *testing.T, src audio.Source, bands ...Band) *Equalizer {
	t.Helper()
	e, err := NewEqualizer(src, &EqualizerOptions{bands})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// Bands that do nothing leave every bit alone.
func TestEqualizerFlat(t *testing.T) {
	s := noise(2, 20000, 3) // over full scale too
	for _, bands := range [][]Band{
		nil,
		GraphicBands([10]float64{}),
		{{Type: LowShelf, Freq: 200}, {Freq: 40000, Gain: 9}, {Type: HighPass, Freq: 4000}},
	} {
		if got := all(t, equalize(t, newClip(8000, 2, s), bands...)); !slices.Equal(got, s) {
			t.Errorf("%v changed the samples", bands)
		}
	}
}

// Response is what the filters do, and the shapes are what the types say.
func TestEqualizerResponse(t *testing.T) {
	const rate = 48000
	for _, c := range []struct {
		band Band
		at   map[float64]float64 // Hz to dB
	}{
		{Band{Freq: 1000, Gain: 9}, map[float64]float64{1000: 9, 40: 0, 20000: 0}},
		{Band{Freq: 100, Gain: -12, Q: 4}, map[float64]float64{100: -12, 1000: 0}},
		{Band{Type: LowShelf, Freq: 200, Gain: 8}, map[float64]float64{20: 8, 200: 4, 10000: 0}},
		{Band{Type: HighShelf, Freq: 4000, Gain: -6}, map[float64]float64{50: 0, 4000: -3, 22000: -6}},
		{Band{Type: LowPass, Freq: 1000}, map[float64]float64{50: 0, 1000: -3.01, 8000: -37.6}},
		{Band{Type: HighPass, Freq: 1000}, map[float64]float64{125: -36.2, 1000: -3.01, 12000: 0}},
	} {
		e := equalize(t, newClip(rate, 1, nil), c.band)
		for hz, want := range c.at {
			if got := e.Response(hz); math.Abs(got-want) > 0.3 {
				t.Errorf("%+v: %.0f Hz: response %.2f dB, want %.2f", c.band, hz, got, want)
			}
			s := all(t, equalize(t, newClip(rate, 1, tone(rate, 1, rate, hz, 0.1)), c.band))
			amp, _ := fit(s[rate/2:], hz/rate)
			if got := db(amp / 0.1); math.Abs(got-e.Response(hz)) > 0.01 {
				t.Errorf("%+v: %.0f Hz comes out with %.3f dB, Response says %.3f", c.band, hz, got, e.Response(hz))
			}
		}
	}
}

// A low and narrow band is where rounding would show.
func TestEqualizerLowBand(t *testing.T) {
	const rate = 192000
	e := equalize(t, newClip(rate, 2, tone(rate, 2, 4*rate, 30, 0.01)), Band{Freq: 30, Gain: 24, Q: 5})
	s := all(t, e)[4*rate:] // the second half
	left := make([]float32, len(s)/2)
	for i := range left {
		left[i] = s[2*i]
	}
	amp, rest := fit(left, 30.0/rate)
	if got := db(amp / 0.01); math.Abs(got-24) > 0.01 || db(rest/amp) > -90 {
		t.Errorf("%.3f dB, the rest at %.0f dB", got, db(rest/amp))
	}
}

// Each channel is filtered alone, whatever way through the code its count
// takes.
func TestEqualizerChannels(t *testing.T) {
	bands := GraphicBands([10]float64{12, -12, 6, -6, 3, -3, 9, -9, 1, -1})
	const n = 5000
	mono := [3][]float32{noise(1, n, 0.5), noise(2, n, 0.5), noise(3, n, 0.5)}
	var want [3][]float32
	for c := range mono {
		want[c] = all(t, equalize(t, newClip(48000, 1, mono[c]), bands...))
	}
	for ch := 2; ch <= 3; ch++ {
		s := make([]float32, n*ch)
		for i := range s {
			s[i] = mono[i%ch][i/ch]
		}
		got := all(t, equalize(t, newClip(48000, ch, s), bands...))
		for i, v := range got {
			// The stereo loop and the other one may round differently
			// where the compiler fuses multiplications.
			if math.Abs(float64(v-want[i%ch][i/ch])) > 1e-6 {
				t.Fatalf("%d channels, sample %d: %v, alone %v", ch, i, v, want[i%ch][i/ch])
			}
		}
	}
}

// A change of the bands does not click.
func TestEqualizerChange(t *testing.T) {
	const rate, hz, amp = 48000, 100, 0.2
	e := equalize(t, newClip(rate, 2, tone(rate, 2, rate, hz, amp)))
	buf := make([]float32, 2*480)
	var out []float32
	rng := rand.New(rand.NewPCG(1, 2))
	for i := 0; ; i++ {
		switch {
		case i == 10:
			e.SetBands([]Band{{Freq: hz, Gain: 12}})
		case i == 30:
			e.SetBands([]Band{{Type: LowShelf, Freq: 500, Gain: -12}, {Freq: hz, Gain: 12}})
		case i == 50:
			e.SetBands(nil)
		case i > 60 && i < 90: // a slider that is dragged
			e.SetBands([]Band{{Freq: hz, Gain: 24*rng.Float64() - 12}})
		}
		n, err := e.ReadFloat32(buf)
		if err != nil {
			break
		}
		out = append(out, buf[:n]...)
	}
	// A jump shows in the second difference. The tone alone has that at
	// the highest gain, and each end of a blend adds the difference of
	// the two sounds over the 960 frames of the blend.
	w := 2 * math.Pi * float64(hz) / rate
	limit := amp*4*w*w + amp*4/960
	for i := 4; i < len(out); i++ {
		if d := math.Abs(float64(out[i] - 2*out[i-2] + out[i-4])); d > limit {
			t.Fatalf("a jump of %.6f at frame %d, limit %.6f", d, i/2, limit)
		}
	}
	// And the change arrives: 30 ms after the first it is all there.
	a, _ := fit(left(out[2*(11*480+480*2):2*29*480]), float64(hz)/rate)
	if got := db(a / amp); math.Abs(got-12) > 0.2 {
		t.Errorf("after the change the tone is at %.2f dB", got)
	}
}

// left returns the first of two channels.
func left(s []float32) []float32 {
	out := make([]float32, len(s)/2)
	for i := range out {
		out[i] = s[2*i]
	}
	return out
}

// SetBands, Bands and Response may run beside the reads.
func TestEqualizerConcurrent(t *testing.T) {
	e := equalize(t, &loop{newClip(48000, 2, noise(1, 4096, 0.5))})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 200 {
			e.SetBands(GraphicBands([10]float64{float64(i % 24), 3}))
			e.Bands()
			e.Response(100)
		}
	}()
	buf := make([]float32, 512)
	for {
		select {
		case <-done:
			return
		default:
			if _, err := e.ReadFloat32(buf); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// Many raised bands on broken samples still give finite ones, and a tail
// does not go on in denormal numbers.
func TestEqualizerExtremes(t *testing.T) {
	bands := make([]Band, MaxBands)
	for i := range bands {
		bands[i] = Band{Freq: 1000, Gain: MaxBandGain, Q: 0.1}
	}
	s := noise(1, 4000, 1)
	s[0], s[1], s[100] = float32(math.NaN()), float32(math.Inf(1)), math.MaxFloat32
	for _, v := range all(t, equalize(t, newClip(48000, 2, s), bands...)) {
		if !(v >= -maxSample && v <= maxSample) {
			t.Fatalf("a sample of %v", v)
		}
	}

	s = make([]float32, 2*48000)
	s[0], s[1] = 1, 1
	e := equalize(t, newClip(48000, 2, s), Band{Freq: 100, Gain: 12})
	all(t, e)
	if slices.ContainsFunc(e.now.state, func(v float64) bool { return v != 0 }) {
		t.Errorf("the filter still rings after a second of silence: %v", e.now.state)
	}
}

func TestEqualizerReset(t *testing.T) {
	bands := []Band{{Freq: 300, Gain: 12}}
	src := newClip(8000, 2, noise(4, 8000, 0.5))
	e := equalize(t, src, bands...)
	want := all(t, e)
	e.SetBands(nil)
	e.SetBands(bands)
	src.pos = 0
	e.Reset()
	if got := all(t, e); !slices.Equal(got, want) {
		t.Error("after Reset the output differs")
	}
}

func TestEqualizerBad(t *testing.T) {
	e := equalize(t, newClip(48000, 2, nil), Band{Freq: 100, Gain: 3})
	nan := math.NaN()
	for _, b := range []Band{
		{}, {Freq: -1}, {Freq: nan}, {Freq: math.Inf(1)},
		{Freq: 100, Gain: 25}, {Freq: 100, Gain: nan},
		{Freq: 100, Q: -1}, {Freq: 100, Q: 51}, {Freq: 100, Q: nan},
		{Type: -1, Freq: 100}, {Type: HighPass + 1, Freq: 100},
	} {
		if err := e.SetBands([]Band{b}); !errors.Is(err, ErrBand) {
			t.Errorf("%+v: %v", b, err)
		}
		if _, err := NewEqualizer(newClip(48000, 2, nil), &EqualizerOptions{[]Band{b}}); !errors.Is(err, ErrBand) {
			t.Errorf("NewEqualizer, %+v: %v", b, err)
		}
	}
	if err := e.SetBands(make([]Band, MaxBands+1)); !errors.Is(err, ErrBand) {
		t.Errorf("too many bands: %v", err)
	}
	got := e.Bands()
	if len(got) != 1 || got[0].Gain != 3 {
		t.Errorf("a refused change changed the bands to %v", got)
	}
	got[0].Gain = 9
	if e.Bands()[0].Gain != 3 {
		t.Error("Bands gives its own slice")
	}
}

func BenchmarkEqualizer(b *testing.B) {
	for _, n := range []int{0, 3, 10} {
		var g [10]float64
		for i := range n {
			g[i] = 6
		}
		b.Run(map[int]string{0: "flat", 3: "3bands", 10: "10bands"}[n], func(b *testing.B) {
			bench(b, func(s audio.Source) (audio.Source, error) {
				return NewEqualizer(s, &EqualizerOptions{GraphicBands(g)})
			})
		})
	}
}
