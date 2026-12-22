package dsp

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

var speeds = []float64{0.5, 0.75, 0.99, 1, 1.01, 1.25, 1.5, 2, 3}

// The stream begins with the first frame and ends with the last, has the
// right length, and stays in step, for every length of a short stream.
func TestTempoLength(t *testing.T) {
	step := 3
	if testing.Short() {
		step = 13
	}
	worst := map[int]float64{}
	for _, rate := range []int{1, 500, 2000, 8000} {
		tol := max(0.015*float64(rate), 6) + 1
		for _, speed := range speeds {
			for n := 1; n < 1500; n += step {
				s := make([]float32, n)
				for i := range s {
					s[i] = float32(i)
				}
				tp := must(NewTempo(newClip(rate, 1, s), speed))
				got := all(t, tp)
				if got[0] != 0 || got[len(got)-1] != float32(n-1) {
					t.Fatalf("%d Hz, speed %v, %d frames: from %v to %v", rate, speed, n, got[0], got[len(got)-1])
				}
				if d := math.Abs(float64(len(got)) - float64(n)/speed); d > tol {
					t.Fatalf("%d Hz, speed %v: %d frames become %d", rate, speed, n, len(got))
				}
				if p := tp.SourceFrames(); p != int64(n) {
					t.Fatalf("%d Hz, speed %v: position %d at the end of %d", rate, speed, p, n)
				}
				for i, v := range got {
					d := math.Abs(float64(v) - speed*float64(i))
					worst[rate] = max(worst[rate], d)
					if rate == 8000 && d > 0.05*float64(rate) {
						t.Fatalf("speed %v, %d frames: frame %d is from %v", speed, n, i, v)
					}
				}
			}
		}
	}
	t.Log("largest distance from the right place, by sample rate:", worst)
}

func TestTempoOne(t *testing.T) {
	s := noise(1, 50000, 1)
	if got := all(t, must(NewTempo(newClip(48000, 2, s), 1))); !slices.Equal(got, s) {
		t.Error("speed 1 changes the samples")
	}
	// Also after another speed: the samples are then the ones of the
	// source, in one piece up to its end.
	tp := must(NewTempo(newClip(48000, 2, s), 2))
	buf := make([]float32, 5000)
	audio.ReadFull(tp, buf)
	tp.SetSpeed(1)
	got := all(t, tp)
	tail := got[len(got)-30000:]
	if !slices.Equal(tail, s[len(s)-30000:]) {
		t.Error("back at speed 1 the samples are not those of the source")
	}
}

// A tone keeps its pitch and its level.
func TestTempoTone(t *testing.T) {
	const rate = 48000
	list := speeds
	if testing.Short() {
		list = []float64{0.75, 1.5, 3}
	}
	for _, speed := range list {
		for _, f := range []float64{40, 100, 240, 440, 1000, 5000, 12000} {
			s := all(t, must(NewTempo(newClip(rate, 1, tone(rate, 1, rate, f, 0.5)), speed)))
			// The level over parts of whole periods, 25 ms long.
			for i := 0; i+1200 <= len(s); i += 300 {
				tol := 0.01
				if i > len(s)-3000 && f < 100 {
					tol = 0.05 // the last join has less choice
				}
				if a := rms(s[i:i+1200]) * math.Sqrt2 / 0.5; math.Abs(a-1) > tol {
					t.Errorf("speed %v, %v Hz: level %.4f at %d", speed, f, a, i)
					break
				}
			}
			// The zero crossings upwards.
			first, last, n := 0.0, 0.0, 0
			for i := 1; i < len(s); i++ {
				if s[i-1] < 0 && s[i] >= 0 {
					last = float64(i) - float64(s[i])/float64(s[i]-s[i-1])
					if n == 0 {
						first = last
					}
					n++
				}
			}
			if got := float64(n-1) / (last - first) * rate; math.Abs(got/f-1) > 0.0015 {
				t.Errorf("speed %v: %v Hz becomes %v Hz", speed, f, got)
			}
		}
	}
}

// Noise has no correlation to join it by; its level must stay too.
func TestTempoNoise(t *testing.T) {
	const rate = 48000
	level := func(s []float32) (lo, hi float64) {
		lo = 9
		for i := 0; i+960 <= len(s); i += 480 {
			a := rms(s[i : i+960])
			lo, hi = min(lo, a), max(hi, a)
		}
		return lo, hi
	}
	s := noise(5, 3*rate, 0.5)
	lo, hi := level(s)
	for _, speed := range speeds {
		if a, b := level(all(t, must(NewTempo(newClip(rate, 1, s), speed)))); a < lo*0.95 || b > hi*1.05 {
			t.Errorf("speed %v: level %.3f to %.3f, in the source %.3f to %.3f", speed, a, b, lo, hi)
		}
	}
}

// voice is like speech: pulses at a pitch that glides from 90 to 180 Hz
// through three resonances, in syllables with silence between them.
func voice(rate, n int) []float32 {
	s := make([]float32, n)
	phase := 0.0
	var a, b [3]float64
	for i := range s {
		at := float64(i) / float64(rate)
		phase += (135 + 45*math.Sin(2*math.Pi*0.7*at)) / float64(rate)
		in := 0.0
		if phase >= 1 {
			phase--
			in = 1
		}
		for k, f := range [3]float64{600, 1200, 2500} {
			r := math.Exp(-math.Pi * 90 / float64(rate))
			v := in + 2*r*math.Cos(2*math.Pi*f/float64(rate))*a[k] - r*r*b[k]
			a[k], b[k] = v, a[k]
			s[i] += float32(v * 0.05 / float64(k+1))
		}
		s[i] *= float32(max(0, math.Sin(2*math.Pi*2.2*at)))
	}
	return s
}

// Speech keeps its syllables: the envelope is that of the source at the
// other speed.
func TestTempoVoice(t *testing.T) {
	const rate, win = 16000, 320
	s := voice(rate, 4*rate)
	envelope := func(s []float32, at float64) float64 {
		i := int(at) - win/2
		return rms(s[max(0, min(i, len(s)-win)):][:win])
	}
	for _, speed := range speeds {
		got := all(t, must(NewTempo(newClip(rate, 1, s), speed)))
		var xy, xx, yy float64
		for i := win; i < len(got)-win; i += 100 {
			x, y := envelope(got, float64(i)), envelope(s, float64(i)*speed)
			xy, xx, yy = xy+x*y, xx+x*x, yy+y*y
		}
		if c := xy / math.Sqrt(xx*yy); c < 0.98 {
			t.Errorf("speed %v: the envelopes match by %.3f only", speed, c)
		}
	}
}

// Beats stay where they belong and are neither lost nor doubled at
// moderate speeds.
func TestTempoBeats(t *testing.T) {
	const rate, every = 16000, 8000
	s := make([]float32, 6*rate)
	hit := noise(3, rate/10, 1)
	for at := every / 2; at < len(s); at += every {
		for i, v := range hit {
			s[at+i] = v * float32(math.Exp(-float64(i)/300))
		}
	}
	for _, speed := range []float64{0.75, 0.9, 1.1, 1.25, 1.5} {
		got := all(t, must(NewTempo(newClip(rate, 1, s), speed)))
		beats := 0
		for i := 0; i < len(got); i++ {
			if v := got[i]; v < 0.4 && v > -0.4 {
				continue
			}
			beats++
			where := (float64(i)*speed - every/2) / every
			if off := math.Abs(where-math.Round(where)) * every / rate; off > 0.05 {
				t.Errorf("speed %v: a beat is %.0f ms off", speed, off*1000)
			}
			i += rate / 5
		}
		if beats != 12 {
			t.Errorf("speed %v: %d beats, want 12", speed, beats)
		}
	}
}

// All channels are cut at the same places: one that is the other turned
// around and quieter stays that.
func TestTempoChannels(t *testing.T) {
	s := make([]float32, 0, 96000)
	for i, v := range voice(48000, 48000) {
		s = append(s, v, -v/2, float32(i))
	}
	for _, speed := range speeds {
		got := all(t, must(NewTempo(newClip(48000, 3, s), speed)))
		for i := 0; i < len(got); i += 3 {
			if got[i+1] != -got[i]/2 {
				t.Fatalf("speed %v: frame %d is %v", speed, i/3, got[i:i+3])
			}
		}
	}
}

func TestSetSpeed(t *testing.T) {
	const rate = 48000
	tp := must(NewTempo(newClip(rate, 1, tone(rate, 1, 10*rate, 200, 0.5)), math.NaN()))
	for _, c := range [][2]float64{{math.NaN(), 1}, {0, MinSpeed}, {-3, MinSpeed}, {99, MaxSpeed}, {math.Inf(1), MaxSpeed}, {1.7, 1.7}} {
		if tp.SetSpeed(c[0]); tp.Speed() != c[1] {
			t.Errorf("SetSpeed(%v) gives %v", c[0], tp.Speed())
		}
	}
	// The position follows the speeds, and a change does not click.
	buf := make([]float32, rate/4)
	want, last, slope := 0.0, float32(0), 2*math.Pi*200/rate*0.5
	for i, speed := range []float64{1, 2, 0.5, 3, 1, 1.3, 0.8, 1} {
		tp.SetSpeed(speed)
		if n, err := audio.ReadFull(tp, buf); n != len(buf) {
			t.Fatal(n, err)
		}
		for k, v := range buf {
			if i+k > 0 && math.Abs(float64(v-last)) > slope*1.2 {
				t.Fatalf("speed %v: step from %v to %v", speed, last, v)
			}
			last = v
		}
		want += speed * float64(len(buf))
		// Up to one piece of 75 ms goes on at the speed before.
		if p := float64(tp.SourceFrames()); math.Abs(p-want) > 0.075*2.5*rate {
			t.Errorf("speed %v: position %v, want about %v", speed, p, want)
		} else {
			want = p
		}
	}
}

// The end is right too when the speed changes all the time.
func TestSetSpeedEnd(t *testing.T) {
	rng := rand.New(rand.NewPCG(8, 8))
	for range 2000 {
		rate := []int{1, 300, 4000}[rng.IntN(3)]
		s := make([]float32, 1+rng.IntN(1500))
		for i := range s {
			s[i] = float32(i + 1)
		}
		tp := must(NewTempo(newClip(rate, 1, s), 0.5+rng.Float64()*2.5))
		var got []float32
		buf := make([]float32, 100)
		for last := int64(0); ; {
			n, err := tp.ReadFloat32(buf[:1+rng.IntN(100)])
			got = append(got, buf[:n]...)
			if p := tp.SourceFrames(); p < last || p > int64(len(s)) {
				t.Fatalf("position %d after %d, length %d", p, last, len(s))
			} else {
				last = p
			}
			if err != nil {
				break
			}
			if rng.IntN(3) == 0 {
				tp.SetSpeed([]float64{0.5, 1, 1, 3, rng.Float64() * 3}[rng.IntN(5)])
			}
		}
		if got[0] != 1 || got[len(got)-1] != float32(len(s)) || tp.SourceFrames() != int64(len(s)) {
			t.Fatalf("%d frames: from %v to %v, position %d", len(s), got[0], got[len(got)-1], tp.SourceFrames())
		}
	}
}

func BenchmarkTempo(b *testing.B) {
	for _, speed := range []float64{0.5, 1, 1.5, 2, 3} {
		b.Run(fmt.Sprint(speed), func(b *testing.B) {
			bench(b, func(s audio.Source) (audio.Source, error) { return NewTempo(s, speed) })
		})
	}
}
