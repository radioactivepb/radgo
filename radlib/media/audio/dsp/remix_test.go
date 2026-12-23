package dsp

import (
	"errors"
	"math"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// factors returns the matrix of a Remix, measured with one pulse in each
// input channel.
func factors(t *testing.T, from, to audio.Layout, opt *RemixOptions) [][]float64 {
	t.Helper()
	ch := from.Channels()
	s := make([]float32, ch*ch)
	for i := range ch {
		s[i*ch+i] = 1
	}
	src := newClip(48000, ch, s)
	src.f.Layout = from
	r := must(NewRemix(src, to, opt))
	if f := r.Format(); f.Layout != to || f.Channels != to.Channels() || f.SampleRate != 48000 {
		t.Errorf("format %+v", f)
	}
	got := all(t, r)
	m := make([][]float64, to.Channels())
	for i := range m {
		for j := range ch {
			m[i] = append(m[i], float64(got[j*len(m)+i]))
		}
	}
	return m
}

func near(a, b [][]float64) bool {
	return slices.EqualFunc(a, b, func(a, b []float64) bool {
		return slices.EqualFunc(a, b, func(a, b float64) bool { return math.Abs(a-b) < 1e-6 })
	})
}

func TestRemixFactors(t *testing.T) {
	const r = math.Sqrt2 / 2
	const q = 1 / (1 + 2*r)
	side51 := audio.Stereo | audio.FrontCenter | audio.LowFrequency | sides
	for _, c := range []struct {
		name     string
		from, to audio.Layout
		keep     bool
		want     [][]float64
	}{
		{"mono to stereo", audio.Mono, audio.Stereo, false, [][]float64{{1}, {1}}},
		{"mono to 5.1", audio.Mono, audio.Surround51, false, [][]float64{{0}, {0}, {1}, {0}, {0}, {0}}},
		{"stereo to mono", audio.Stereo, audio.Mono, false, [][]float64{{0.5, 0.5}}},
		{"stereo to mono, kept", audio.Stereo, audio.Mono, true, [][]float64{{r, r}}},
		{"stereo to 5.1", audio.Stereo, audio.Surround51, false, [][]float64{{1, 0}, {0, 1}, {0, 0}, {0, 0}, {0, 0}, {0, 0}}},
		{"5.1 to stereo", audio.Surround51, audio.Stereo, false, [][]float64{{q, 0, r * q, 0, r * q, 0}, {0, q, r * q, 0, 0, r * q}}},
		{"5.1 to stereo, kept", audio.Surround51, audio.Stereo, true, [][]float64{{1, 0, r, 0, r, 0}, {0, 1, r, 0, 0, r}}},
		{"5.1 to mono, kept", audio.Surround51, audio.Mono, true, [][]float64{{r, r, 1, 0, .5, .5}}},
		{"5.1 side to back", side51, audio.Surround51, false, [][]float64{{1, 0, 0, 0, 0, 0}, {0, 1, 0, 0, 0, 0}, {0, 0, 1, 0, 0, 0}, {0, 0, 0, 1, 0, 0}, {0, 0, 0, 0, 1, 0}, {0, 0, 0, 0, 0, 1}}},
		{"height", audio.Stereo | audio.TopFrontLeft | audio.TopFrontRight, audio.Stereo, true, [][]float64{{1, 0, r, 0}, {0, 1, 0, r}}},
	} {
		if got := factors(t, c.from, c.to, &RemixOptions{KeepLevel: c.keep}); !near(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// Every pair of layouts works, loses no channel except the low frequency
// one, and cannot clip: full scale of the worst signs stays within 1.
func TestRemixAll(t *testing.T) {
	layouts := []audio.Layout{audio.Mono, audio.Stereo, audio.Quad, audio.Surround50, audio.Surround51, audio.DefaultLayout(7), audio.Surround71,
		audio.FrontLeft, audio.BackCenter, sides, audio.Stereo | audio.LowFrequency, 1<<18 - 1, 1<<18 - 1 - audio.LowFrequency}
	for s := audio.Layout(1); s <= audio.TopBackRight; s <<= 1 {
		layouts = append(layouts, s)
	}
	for _, from := range layouts {
		for _, to := range layouts {
			if to&audio.FrontCenter == 0 && to&audio.Stereo != audio.Stereo && from != to {
				if _, err := NewRemix(&clip{f: audio.Format{SampleRate: 1, Channels: from.Channels(), Layout: from}}, to, nil); !errors.Is(err, ErrFormat) {
					t.Errorf("%#x to %#x: %v", from, to, err)
				}
				continue
			}
			m := factors(t, from, to, nil)
			col := 0
			for s := audio.Layout(1); s <= from; s <<= 1 {
				if from&s == 0 {
					continue
				}
				sum := 0.0
				for _, row := range m {
					sum += row[col]
				}
				if want := s != audio.LowFrequency || to&s != 0; (sum > 0) != want {
					t.Errorf("%#x to %#x: speaker %#x comes out with %v", from, to, s, sum)
				}
				col++
			}
			// All at full scale.
			ones := slices.Repeat([]float32{1}, from.Channels())
			src := newClip(1, from.Channels(), ones)
			src.f.Layout = from
			for i, v := range all(t, must(NewRemix(src, to, nil))) {
				if v > 1 {
					t.Errorf("%#x to %#x: channel %d clips with %v", from, to, i, v)
				}
			}
		}
	}
}

func TestRemixLayouts(t *testing.T) {
	// Without a layout the usual one is assumed.
	s := noise(1, 600, 1)
	src := newClip(8000, 6, s)
	got := all(t, must(NewRemix(src, audio.Stereo, nil)))
	src = newClip(8000, 6, s)
	src.f.Layout = audio.Surround51
	if !slices.Equal(got, all(t, must(NewRemix(src, audio.Stereo, nil)))) {
		t.Error("layout 0 is not 5.1")
	}
	src = newClip(8000, 2, s)
	r := must(NewRemix(src, audio.Stereo, nil))
	if f := r.Format(); f.Layout != audio.Stereo {
		t.Errorf("format %+v", f)
	}
	if !slices.Equal(all(t, r), s) {
		t.Error("stereo to stereo changes the samples")
	}
	for _, c := range []struct {
		ch int
		to audio.Layout
	}{{9, audio.Stereo}, {2, 0}, {2, audio.LowFrequency}, {2, audio.FrontLeft}, {2, sides}} {
		if _, err := NewRemix(newClip(8000, c.ch, nil), c.to, nil); !errors.Is(err, ErrFormat) {
			t.Errorf("%d channels to %#x: %v", c.ch, c.to, err)
		}
	}
}

func TestRemixMatrix(t *testing.T) {
	m := [][]float64{{0, 1}, {1, 0}, {0.5, -2}}
	r := must(NewRemix(newClip(8000, 2, []float32{0.25, 0.5, -1, 1}), 0, &RemixOptions{Matrix: m}))
	m[0][0] = 9
	if f := r.Format(); f.Channels != 3 || f.Layout != 0 {
		t.Errorf("format %+v", f)
	}
	if got := all(t, r); !slices.Equal(got, []float32{0.5, 0.25, -0.875, 1, -1, -2.5}) {
		t.Errorf("got %v", got)
	}
	for _, c := range []struct {
		to audio.Layout
		m  [][]float64
	}{
		{0, [][]float64{}},
		{audio.Stereo, [][]float64{{1, 0}}},
		{audio.Mono, [][]float64{{1}}},
		{audio.Mono, [][]float64{{1, 0, 0}}},
		{audio.Mono, [][]float64{{1, math.NaN()}}},
		{audio.Mono, [][]float64{{math.Inf(1), 0}}},
		{audio.Mono, [][]float64{{0, math.Inf(-1)}}},
		{audio.Mono, [][]float64{{1e300, -1e300}}}, // would be NaN
		{audio.Mono, [][]float64{{1, -1.001e6}}},
	} {
		if _, err := NewRemix(newClip(8000, 2, nil), c.to, &RemixOptions{Matrix: c.m}); !errors.Is(err, ErrFormat) {
			t.Errorf("%#x, %v: %v", c.to, c.m, err)
		}
	}
	// The largest factors give no infinity and no NaN.
	inf := float32(math.Inf(1))
	big := must(NewRemix(newClip(8000, 2, []float32{1e5, 0, inf, inf, -inf, inf, 0, 0}), 0, &RemixOptions{Matrix: [][]float64{{1e6, -1e6}}}))
	if got := all(t, big); !slices.Equal(got, []float32{maxSample, 0, -maxSample, 0}) {
		t.Errorf("got %v", got)
	}
}

func BenchmarkRemix(b *testing.B) {
	bench(b, func(s audio.Source) (audio.Source, error) { return NewRemix(s, audio.Mono, nil) })
}
