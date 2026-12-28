package dsp

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// ffmpeg sends s through a filter of ffmpeg.
func ffmpeg(t *testing.T, s []float32, rate int, layout, filter string) []float32 {
	t.Helper()
	raw, _ := binary.Append(nil, binary.LittleEndian, s)
	c := exec.Command("ffmpeg", "-v", "error", "-f", "f32le", "-ar", fmt.Sprint(rate), "-ch_layout", layout, "-i", "-",
		"-af", filter, "-f", "f32le", "-c:a", "pcm_f32le", "-")
	c.Stdin = bytes.NewReader(raw)
	var stderr bytes.Buffer
	c.Stderr = &stderr
	raw, err := c.Output()
	if err != nil {
		t.Fatalf("ffmpeg %s: %v\n%s", filter, err, stderr.Bytes())
	}
	out := make([]float32, len(raw)/4)
	if _, err := binary.Decode(raw, binary.LittleEndian, out); err != nil && len(out) > 0 {
		t.Fatal(err)
	}
	return out
}

func needRef(t *testing.T) {
	if os.Getenv("RADLIB_DSP_REF") == "" {
		t.Skip("RADLIB_DSP_REF not set")
	}
}

// TestFFmpegResample compares the resampler with the soxr library and
// with ffmpeg's own resampler: the same samples, at the same time.
// RADLIB_DSP_REF=1 enables it.
func TestFFmpegResample(t *testing.T) {
	needRef(t)
	for _, c := range [][2]int{{44100, 48000}, {48000, 44100}, {48000, 96000}, {96000, 44100}, {44100, 44101}, {48000, 8000}, {8000, 48000}, {192000, 48000}, {11025, 48000}} {
		in, out := c[0], c[1]
		// Tones that both filters keep. exact has them at the output rate.
		rng := rand.New(rand.NewPCG(uint64(in), uint64(out)))
		s, exact := make([]float32, 2*in), make([]float32, 2*out)
		x, y := make([]float64, 2*in), make([]float64, 2*out)
		for range 40 {
			w := 2 * math.Pi * rng.Float64() * 0.84 * float64(min(in, out)) / 2
			p := rng.Float64() * 2 * math.Pi
			for i := range x {
				x[i] += 0.02 * math.Sin(w*float64(i)/float64(in)+p)
			}
			for i := range y {
				y[i] += 0.02 * math.Sin(w*float64(i)/float64(out)+p)
			}
		}
		for i, v := range x {
			s[i] = float32(v)
		}
		for i, v := range y {
			exact[i] = float32(v)
		}
		for _, q := range []struct {
			q     Quality
			ref   string
			worst float64 // difference in dB below the signal
		}{
			// Where the ratio is not a small one, soxr itself is only so
			// close to the exact wave; the log shows it.
			{QualityBest, "resampler=soxr:precision=28", -80},
			{QualityBest, "filter_size=512:cutoff=0.97:exact_rational=1:filter_type=kaiser:kaiser_beta=12", -120},
			{QualityFast, "resampler=soxr:precision=28", -70},
		} {
			got := all(t, must(NewResampler(newClip(in, 1, s), out, &ResamplerOptions{q.q})))
			want := ffmpeg(t, s, in, "mono", fmt.Sprintf("aresample=%d:osf=flt:%s", out, q.ref))
			n := min(len(got), len(want))
			a, b := n/8, n*7/8
			apart := func(x, y []float32) float64 {
				diff := make([]float32, b-a)
				for i := range diff {
					diff[i] = x[a+i] - y[a+i]
				}
				return db(rms(diff) / rms(y[a:b]))
			}
			d := apart(got, want)
			t.Logf("%d to %d, quality %d, %.14s: difference %.0f dB; from the exact wave: %.0f dB, ffmpeg %.0f dB", in, out, q.q, q.ref, d, apart(got, exact), apart(want, exact))
			if d > q.worst || len(want) != len(got) {
				t.Errorf("%d to %d, quality %d: %.0f dB away from ffmpeg %s", in, out, q.q, d, q.ref)
			}
		}
	}
}

// TestFFmpegRemix compares the factors with those of ffmpeg, for every
// pair of layouts with a name.
func TestFFmpegRemix(t *testing.T) {
	needRef(t)
	layouts := []struct {
		name string
		l    audio.Layout
	}{
		{"mono", audio.Mono}, {"stereo", audio.Stereo}, {"2.1", audio.Stereo | audio.LowFrequency},
		{"3.0", audio.Stereo | audio.FrontCenter}, {"quad", audio.Quad}, {"quad(side)", audio.Stereo | sides},
		{"4.0", audio.Stereo | audio.FrontCenter | audio.BackCenter},
		{"5.0", audio.Surround50}, {"5.1", audio.Surround51}, {"5.1(side)", 0x60f}, {"6.1", audio.DefaultLayout(7)}, {"7.1", audio.Surround71},
		{"7.1(wide)", audio.Surround51 | audio.FrontLeftOfCenter | audio.FrontRightOfCenter},
	}
	for _, from := range layouts {
		for _, to := range layouts {
			if from.l == to.l {
				continue
			}
			if to.name == "6.1" && from.l&backs != 0 && from.l&sides == 0 {
				continue // ffmpeg folds the back pair into the back centre, Remix moves it to the free side pair
			}
			ch := from.l.Channels()
			s := make([]float32, ch*ch)
			for i := range ch {
				s[i*ch+i] = 1
			}
			src := newClip(48000, ch, s)
			src.f.Layout = from.l
			got := all(t, must(NewRemix(src, to.l, nil)))
			want := ffmpeg(t, s, 48000, from.name, "aresample=osf=flt:rematrix_maxval=1:ochl="+to.name)
			if from.l == audio.Mono && to.l&audio.FrontCenter == 0 {
				for i := range want { // Remix copies mono at full level, ffmpeg at -3 dB
					want[i] *= math.Sqrt2
				}
			}
			worst := 0.0
			for i := range got {
				worst = max(worst, math.Abs(float64(got[i]-want[i])))
			}
			if worst > 1e-6 {
				t.Errorf("%s to %s: %v, ffmpeg has %v", from.name, to.name, got, want)
			}
		}
	}
}

// TestFFmpegEqualizer compares the equalizer's filters with those of
// ffmpeg, which follow the same formulas. RADLIB_DSP_REF=1 enables it.
func TestFFmpegEqualizer(t *testing.T) {
	needRef(t)
	s := noise(5, 2*48000, 0.2)
	for _, c := range []struct {
		band   Band
		filter string
	}{
		{Band{Freq: 1000, Gain: 9}, "equalizer=f=1000:t=q:w=1.4142135623730951:g=9"},
		{Band{Freq: 60, Gain: -12, Q: 4}, "equalizer=f=60:t=q:w=4:g=-12"},
		{Band{Type: LowShelf, Freq: 200, Gain: 8}, "lowshelf=f=200:t=q:w=0.7071067811865476:g=8"},
		{Band{Type: HighShelf, Freq: 4000, Gain: -6}, "highshelf=f=4000:t=q:w=0.7071067811865476:g=-6"},
		{Band{Type: LowPass, Freq: 1000}, "lowpass=f=1000:t=q:w=0.7071067811865476"},
		{Band{Type: HighPass, Freq: 1000}, "highpass=f=1000:t=q:w=0.7071067811865476"},
	} {
		want := ffmpeg(t, s, 48000, "stereo", c.filter+":precision=f64")
		got := all(t, must(NewEqualizer(newClip(48000, 2, s), &EqualizerOptions{[]Band{c.band}})))
		if len(got) != len(want) {
			t.Fatalf("%s: %d and %d samples", c.filter, len(got), len(want))
		}
		diff := make([]float32, len(got))
		for i := range diff {
			diff[i] = got[i] - want[i]
		}
		d := db(rms(diff) / rms(want))
		t.Logf("%s: %.0f dB apart", c.filter, d)
		if d > -100 {
			t.Errorf("%s: %.0f dB apart", c.filter, d)
		}
	}
}
