package dsp

import (
	"io"
	"math"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/media/audio"
)

func TestGainTransparent(t *testing.T) {
	s := noise(1, 20000, 1)
	s[5], s[6], s[7] = 1, -1, math.SmallestNonzeroFloat32
	if got := all(t, must(NewGain(newClip(48000, 2, s), nil))); !slices.Equal(got, s) {
		t.Error("0 dB changes samples that are not over full scale")
	}
	want := make([]float32, len(s))
	half := float32(math.Pow(10, -0.3))
	for i, v := range s {
		want[i] = v * half
	}
	if got := all(t, must(NewGain(newClip(48000, 2, s), &GainOptions{Gain: -6}))); !slices.Equal(got, want) {
		t.Error("-6 dB is not a plain factor")
	}
}

// What is not near a loud part passes bit for bit, before and after it.
func TestLimiterComesBack(t *testing.T) {
	const rate = 48000
	s := noise(2, 5*rate, 0.9)
	for i := rate; i < rate+100; i++ {
		s[i] *= 3
	}
	s[rate+50] = 1e9 // the most the limiter can turn down
	got := all(t, must(NewGain(newClip(rate, 1, s), nil)))
	before := rate - rate*attackMillis/1000 - 1
	if !slices.Equal(got[:before], s[:before]) {
		t.Error("changed long before the peak")
	}
	if i := rate*27/10 + 100; !slices.Equal(got[i:], s[i:]) {
		t.Error("still changed 1.7 s after the peak")
	}
	// Half a second later the difference cannot be heard.
	for i := rate * 3 / 2; i < 2*rate; i++ {
		if math.Abs(float64(got[i]-s[i])) > 0.01 {
			t.Fatalf("sample %d is %v, was %v", i, got[i], s[i])
		}
	}
}

// Nothing is ever outside full scale, and the limiter does not turn down
// more than it must.
func TestLimiterCeiling(t *testing.T) {
	for _, rate := range []int{1, 150, 1000, 48000} {
		for _, ch := range []int{1, 2, 5} {
			step := 5
			if testing.Short() || testutil.RaceEnabled {
				step = 15
			}
			for gain := 0; gain <= MaxGain; gain += step {
				s := noise(uint64(gain), 6000*ch, 1.5)
				for i := range s { // quiet and loud parts
					s[i] *= float32(math.Abs(math.Sin(float64(i/ch) / 700)))
				}
				got := all(t, must(NewGain(newClip(rate, ch, s), &GainOptions{Gain: float64(gain)})))
				var top float32
				for _, v := range got {
					top = max(top, v, -v)
				}
				if top > 1 || top < 0.999 {
					t.Errorf("%d Hz, %d channels, %d dB: peak %v", rate, ch, gain, top)
				}
			}
		}
	}
}

// The channels keep their balance, and the signs stay.
func TestLimiterLinked(t *testing.T) {
	s := noise(9, 40000, 1)
	for i := 0; i < len(s); i += 2 {
		s[i+1] = s[i] / 4
	}
	got := all(t, must(NewGain(newClip(44100, 2, s), &GainOptions{Gain: 10})))
	for i := 0; i < len(s); i += 2 {
		if math.Abs(float64(got[i+1]-got[i]/4)) > 1e-7 || float64(got[i])*float64(s[i]) < 0 {
			t.Fatalf("frame %d: %v becomes %v", i/2, s[i:i+2], got[i:i+2])
		}
	}
}

// A steady tone that is too loud stays a clean tone.
func TestLimiterDistortion(t *testing.T) {
	for _, gain := range []float64{1, 6, 20} {
		for _, f := range []float64{40, 100, 440, 5000} {
			got := all(t, must(NewGain(newClip(48000, 1, tone(48000, 1, 48000, f, 1)), &GainOptions{Gain: gain})))[24000:]
			amp, rest := fit(got, f/48000)
			if d := db(rest / (amp / math.Sqrt2)); d > -110 || math.Abs(amp-1) > 0.001 {
				t.Errorf("%v dB, %v Hz: amplitude %v, distortion %.0f dB", gain, f, amp, d)
			}
		}
	}
}

func TestSetGain(t *testing.T) {
	const rate = 48000
	s := slices.Repeat([]float32{0.5}, 3*rate)
	for _, noLimit := range []bool{false, true} {
		g := must(NewGain(newClip(rate, 1, s), &GainOptions{NoLimit: noLimit}))
		read := func(n int) []float32 {
			buf := make([]float32, n)
			if n, err := audio.ReadFull(g, buf); n != len(buf) {
				t.Fatal(n, err)
			}
			return buf
		}
		read(100)
		var last float32 = 0.5
		for _, c := range []struct{ set, get, want float64 }{
			{-20, -20, 0.05},
			{math.Inf(-1), math.Inf(-1), 0},
			{0, 0, 0.5},
			{6, 6, min(1, 0.5*math.Pow(10, 0.3))},
			{math.NaN(), 0, 0.5},
			{-6, -6, 0.5 * math.Pow(10, -0.3)},
		} {
			g.SetGain(c.set)
			if g.Gain() != c.get {
				t.Errorf("Gain is %v after SetGain(%v)", g.Gain(), c.set)
			}
			got := read(rate / 4)
			for i, v := range got {
				if math.Abs(float64(v-last)) > 0.0012 {
					t.Fatalf("limit %v, to %v dB: step of %v at %d", !noLimit, c.set, v-last, i)
				}
				last = v
			}
			if last != float32(c.want) && math.Abs(float64(last)-c.want) > 1e-7 {
				t.Errorf("limit %v, at %v dB: %v, want %v", !noLimit, c.set, last, c.want)
			}
		}
	}
	g := must(NewGain(newClip(rate, 1, s), &GainOptions{Gain: 1000, NoLimit: true}))
	if g.Gain() != MaxGain || all(t, g)[0] != 500 {
		t.Error("gain is not limited to MaxGain")
	}
}

// Without a limiter nothing is read ahead, with it 5 ms.
func TestGainReadsAhead(t *testing.T) {
	for _, noLimit := range []bool{false, true} {
		src := newClip(48000, 2, noise(1, 20000, 1))
		g := must(NewGain(src, &GainOptions{NoLimit: noLimit}))
		n, err := g.ReadFloat32(make([]float32, 200))
		if err != nil {
			t.Fatal(err)
		}
		want := n
		if !noLimit {
			want += 2 * 239
		}
		if src.pos != want {
			t.Errorf("limit %v: %d samples read for %d", !noLimit, src.pos, n)
		}
	}
}

// Setters may run while another goroutine reads (for the race detector).
func TestSettersRace(t *testing.T) {
	g := must(NewGain(newClip(8000, 1, noise(1, 80000, 1)), nil))
	tp := must(NewTempo(g, &TempoOptions{1}))
	m := must(NewMixer(tp.Format()))
	in := must(m.Add(tp, nil))
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 2000 {
			g.SetGain(float64(i%20 - 10))
			tp.SetSpeed(0.5 + float64(i%25)/10)
			in.SetGain(g.Gain() * tp.Speed())
			if p := tp.SourceFrames(); p < 0 || p > 80000 {
				t.Errorf("position %d", p)
			}
			if i%100 == 0 {
				if _, err := m.Add(newClip(8000, 1, noise(1, 500, 1)), &InputOptions{in.Gain()}); err != nil {
					t.Error(err)
				}
			}
			_ = in.Err()
		}
		in.Remove()
		m.Finish()
	}()
	buf := make([]float32, 64)
	for {
		if _, err := m.ReadFloat32(buf); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
	}
	<-done
	<-in.Done()
}

func BenchmarkGain(b *testing.B) {
	for _, c := range []struct {
		name string
		o    GainOptions
	}{{"plain", GainOptions{Gain: 6, NoLimit: true}}, {"idle", GainOptions{}}, {"limiting", GainOptions{Gain: 6}}} {
		b.Run(c.name, func(b *testing.B) {
			bench(b, func(s audio.Source) (audio.Source, error) { return NewGain(s, &c.o) })
		})
	}
}
