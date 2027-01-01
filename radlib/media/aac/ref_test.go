package aac

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// readAll reads the rest of a file.
func readAll(t testing.TB, r *Reader) []float32 {
	t.Helper()
	var got []float32
	buf := make([]float32, 8192*r.Format().Channels)
	for {
		n, err := r.ReadFloat32(buf)
		got = append(got, buf[:n]...)
		if errors.Is(err, io.EOF) {
			return got
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// compare decodes a file with FFmpeg too and says how far apart the two are.
func compare(t *testing.T, name string) float64 {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(b), nil)
	if err != nil {
		t.Fatal(err)
	}
	r.dec.noise0 = steadyNoise()
	got := readAll(t, r)
	args := []string{"-i", name}
	if r.Format().Channels == 1 {
		args = append(args, "-af", "pan=mono|c0=c0")
	}
	want := floats(ffmpeg(t, append(args, "-f", "f32le", "-")...))
	if len(got) == 0 || r.Length() >= 0 && int64(len(got)) != r.Length()*int64(r.Format().Channels) {
		t.Errorf("%d values, length %d", len(got), r.Length())
	}
	if d := len(got) - len(want); d != 0 {
		t.Logf("%d values, FFmpeg has %d", len(got), len(want))
	}
	return snr(got, want)
}

// TestFFmpegLC compares plain AAC of FFmpeg's encoder with FFmpeg's decoder.
func TestFFmpegLC(t *testing.T) {
	if os.Getenv("RADLIB_AAC_REF") == "" {
		t.Skip("RADLIB_AAC_REF is not set")
	}
	dir := t.TempDir()
	for i, c := range []struct {
		rate   int
		layout string
		args   []string
		least  float64
	}{
		{rate: 8000, layout: "mono"}, {rate: 11025, layout: "stereo"}, {rate: 16000, layout: "mono"}, {rate: 22050, layout: "stereo"},
		{rate: 32000, layout: "stereo"}, {rate: 44100, layout: "mono"}, {rate: 44100, layout: "stereo"}, {rate: 48000, layout: "stereo"},
		{rate: 64000, layout: "stereo"}, {rate: 96000, layout: "stereo"}, {rate: 48000, layout: "3.0"}, {rate: 48000, layout: "4.0"},
		{rate: 48000, layout: "5.0"}, {rate: 48000, layout: "5.1"}, {rate: 48000, layout: "7.1"},
		{rate: 48000, layout: "stereo", args: []string{"-aac_pce", "1"}},
		{rate: 48000, layout: "stereo", args: []string{"-aac_coder", "fast"}},
		// The noise is other noise.
		{rate: 44100, layout: "stereo", args: []string{"-aac_pns", "1"}, least: 25},
	} {
		t.Run(fmt.Sprint(c.rate, c.layout, c.args), func(t *testing.T) {
			t.Parallel()
			name := filepath.Join(dir, fmt.Sprint(i, ".m4a"))
			args := []string{"-f", "lavfi", "-i", fmt.Sprintf("aevalsrc=exprs='0.3*sin(2*PI*t*(200+300*t))+0.1*random(0)*lt(mod(t\\,0.5)\\,0.02)':s=%d:d=4", c.rate),
				"-af", "aformat=channel_layouts=" + c.layout, "-c:a", "aac", "-aac_pns", "0"}
			ffmpeg(t, append(append(args, c.args...), name)...)
			least := c.least
			if least == 0 {
				least = 110
			}
			q := compare(t, name)
			t.Logf("%.1f dB", q)
			if q < least {
				t.Error("not the sound FFmpeg makes")
			}
		})
	}
}

// TestFiles compares the files of the folder RADLIB_AAC_FILES with FFmpeg's
// decoder. HE-AAC, which FFmpeg's encoder can't make, is checked with these.
func TestFiles(t *testing.T) {
	dir := os.Getenv("RADLIB_AAC_FILES")
	if dir == "" {
		t.Skip("RADLIB_AAC_FILES is not set")
	}
	names, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, name := range names {
		t.Run(filepath.Base(name), func(t *testing.T) {
			t.Parallel()
			q := compare(t, name)
			t.Logf("%.1f dB", q)
			if q < 60 {
				t.Error("not the sound FFmpeg makes")
			}
		})
	}
}
