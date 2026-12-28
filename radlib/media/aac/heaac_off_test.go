//go:build radgo_no_heaac

package aac

import (
	"math"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// TestCoreOnly plays HE-AAC files without what HE-AAC adds: they are as long,
// and have the low notes, at half the rate.
func TestCoreOnly(t *testing.T) {
	for name, channels := range map[string]int{"he": 2, "hev2": 1} {
		t.Run(name, func(t *testing.T) {
			r := open(t, testFile(t, name+".m4a"))
			if want := (audio.Format{SampleRate: 22050, Channels: channels, Layout: audio.DefaultLayout(channels)}); r.Format() != want {
				t.Errorf("format %+v, want %+v", r.Format(), want)
			}
			got := readAll(t, r)
			full := decoded(t, name+".flac") // stereo at 44100 Hz
			frames := len(got) / channels
			if d := frames - len(full)/4; d < -1 || d > 1 {
				t.Errorf("%d frames, want %d", frames, len(full)/4)
			}
			if math.Abs(loudness(got)-loudness(full)) > 1 {
				t.Errorf("%.1f dB, want %.1f dB", loudness(got), loudness(full))
			}
		})
	}
}

func loudness(x []float32) float64 {
	var sum float64
	for _, v := range x {
		sum += float64(v) * float64(v)
	}
	return 10 * math.Log10(sum/float64(len(x)))
}
