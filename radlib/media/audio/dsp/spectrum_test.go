package dsp

import (
	"errors"
	"math"
	"math/cmplx"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// The transform is the sum that defines it.
func TestFFT(t *testing.T) {
	for _, n := range []int{2, 4, 8, 64, 512} {
		x, y := noise(1, n, 1), noise(2, n, 1)
		re, im := make([]float64, n), make([]float64, n)
		for i := range n {
			re[i], im[i] = float64(x[i]), float64(y[i])
		}
		newFFT(n).transform(re, im)
		for k := range n {
			var sum complex128
			for i := range n {
				sum += complex(float64(x[i]), float64(y[i])) * cmplx.Rect(1, -2*math.Pi*float64(k*i%n)/float64(n))
			}
			if d := cmplx.Abs(sum - complex(re[k], im[k])); d > 1e-9 {
				t.Fatalf("n %d, bin %d: off by %g", n, k, d)
			}
		}
	}
}

func spectrum(t *testing.T, rate, ch int, opt *SpectrumOptions) *Spectrum {
	t.Helper()
	s, err := NewSpectrum(audio.Format{SampleRate: rate, Channels: ch}, opt)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// A tone at full scale reads 0 dB, in its bin and in its band, whatever
// the number of bands.
func TestSpectrumTone(t *testing.T) {
	const rate, size = 48000, 4096
	for _, ch := range []int{1, 2} {
		s := spectrum(t, rate, ch, nil)
		if s.Size() != size {
			t.Fatalf("size %d", s.Size())
		}
		bins := make([]float32, size/2+1)
		for _, bin := range []int{5, 86, 1000} {
			hz := float64(bin) * rate / size
			x := tone(rate, ch, size+100, hz, 1)
			s.Bins(bins, x)
			if math.Abs(float64(bins[bin])) > 0.01 {
				t.Errorf("%d channels, %.0f Hz: bin at %.3f dB", ch, hz, bins[bin])
			}
			if bins[bin+10] > -80 {
				t.Errorf("%d channels, %.0f Hz: ten bins away %.1f dB", ch, hz, bins[bin+10])
			}
			for _, count := range []int{3, 10, 31} {
				bands := make([]float32, count)
				s.Bands(bands, x)
				top := 0
				for i, v := range bands {
					if v > bands[top] {
						top = i
					}
				}
				low, high := s.Band(top, count)
				// The window spreads the tone over its bin and the next
				// ones, so near the edge of a band a part is next door.
				if hz < low || hz > high {
					t.Errorf("%d channels, %.0f Hz: loudest band %d of %d is %.0f to %.0f Hz", ch, hz, top, count, low, high)
				}
				sum := 0.0
				for _, v := range bands {
					sum += math.Pow(10, float64(v)/10)
				}
				if got := 10 * math.Log10(sum); math.Abs(got) > 0.05 && low > 30 {
					t.Errorf("%d channels, %.0f Hz: the %d bands add up to %.3f dB", ch, hz, count, got)
				}
			}
		}
	}
}

// Channels count by their power.
func TestSpectrumChannels(t *testing.T) {
	const rate, size, bin = 48000, 4096, 100
	hz := float64(bin) * rate / size
	mono := tone(rate, 1, size, hz, 1)
	bins := make([]float32, size/2+1)
	for _, c := range []struct {
		factors []float32
		want    float64
	}{
		{[]float32{1, -1}, 0},            // out of phase does not cancel
		{[]float32{1, 0}, -3.01},         // one side
		{[]float32{0, 1}, -3.01},         // the other
		{[]float32{0, 0, 1}, -3.01},      // the third is on the left
		{[]float32{.5, 0, .5, 0}, -3.01}, // added up
	} {
		ch := len(c.factors)
		x := make([]float32, size*ch)
		for i := range x {
			x[i] = mono[i/ch] * c.factors[i%ch]
		}
		spectrum(t, rate, ch, nil).Bins(bins, x)
		if math.Abs(float64(bins[bin])-c.want) > 0.02 {
			t.Errorf("%v: %.3f dB, want %.2f", c.factors, bins[bin], c.want)
		}
	}
}

// Silence, short input, broken samples.
func TestSpectrumEdges(t *testing.T) {
	s := spectrum(t, 8000, 2, &SpectrumOptions{Size: 64})
	bands := make([]float32, 100) // more than there are bins
	for _, x := range [][]float32{nil, {1}, make([]float32, 1000), {float32(math.NaN()), float32(math.Inf(-1))}} {
		s.Bands(bands, x)
		if slices.ContainsFunc(bands, func(v float32) bool { return v != Floor }) {
			t.Errorf("%d samples of silence: %v", len(x), bands)
		}
	}
	long := []float32{0, 0, 0, 0, 7, 7, 7, 7, 7}
	s.Bins(long, noise(1, 200, 0.5))
	if long[0] == 0 || long[8] != 7 && len(long) < 9 {
		t.Errorf("%v", long)
	}
	s.Bands(nil, nil)
	s.Bins(nil, nil)
	if _, high := s.Band(9, 10); math.Abs(high-4000) > 1e-9 {
		t.Errorf("the last band ends at %v", high)
	}
	// Only the last Size frames count.
	x := append(tone(8000, 2, 64, 1000, 1), make([]float32, 128)...)
	a := make([]float32, 33)
	s.Bins(a, x)
	if slices.Max(a) != Floor {
		t.Errorf("a tone from before shows: %v", a)
	}
}

func TestSpectrumBad(t *testing.T) {
	f := audio.Format{SampleRate: 48000, Channels: 2}
	for _, o := range []SpectrumOptions{
		{Size: 32}, {Size: 1 << 17}, {Size: 1000}, {Size: -64},
		{Low: 30000}, {Low: -1}, {Low: 500, High: 100}, {High: math.NaN()},
	} {
		if _, err := NewSpectrum(f, &o); !errors.Is(err, ErrFormat) {
			t.Errorf("%+v: %v", o, err)
		}
	}
	if _, err := NewSpectrum(audio.Format{}, nil); !errors.Is(err, ErrFormat) {
		t.Errorf("no format: %v", err)
	}
	for rate, size := range map[int]int{8000: 512, 44100: 4096, 96000: 8192, 1: 64, MaxSampleRate: MaxSpectrumSize} {
		if got := spectrum(t, rate, 1, &SpectrumOptions{Low: rate0(rate)}).Size(); got != size {
			t.Errorf("%d Hz: size %d, want %d", rate, got, size)
		}
	}
}

// rate0 is a lowest frequency that every rate has.
func rate0(rate int) float64 { return min(float64(rate)/100, 20) }

func TestLevels(t *testing.T) {
	x := tone(48000, 2, 4800, 1000, 1)
	for i := 1; i < len(x); i += 2 {
		x[i] *= 0.5
	}
	l := make([]ChannelLevel, 2)
	Levels(l, x)
	for c, want := range [][2]float64{{0, -3.01}, {-6.02, -9.03}} {
		if math.Abs(float64(l[c].Peak)-want[0]) > 0.02 || math.Abs(float64(l[c].RMS)-want[1]) > 0.01 {
			t.Errorf("channel %d: %+v, want %v", c, l[c], want)
		}
	}
	for _, x := range [][]float32{nil, {1}, make([]float32, 100), {float32(math.NaN()), float32(math.NaN())}} {
		Levels(l, x)
		if l[0] != (ChannelLevel{Floor, Floor}) || l[1] != (ChannelLevel{Floor, Floor}) {
			t.Errorf("%v: %v", x, l)
		}
	}
	Levels(nil, x)
}

func BenchmarkSpectrum(b *testing.B) {
	f := audio.Format{SampleRate: 48000, Channels: 2}
	s := must(NewSpectrum(f, nil))
	x := noise(1, 2*s.Size(), 0.5)
	bands := make([]float32, 31)
	b.ReportAllocs()
	for b.Loop() {
		s.Bands(bands, x)
	}
}
