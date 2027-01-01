package wav_test

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/media/wav"
)

func TestExactTrackFrames(t *testing.T) {
	for _, rate := range []int{44100, 48000} {
		for _, scale := range []int{rate, 2 * rate, 1000 * rate} {
			p := numbered(rate, scale, 8, 0, 8)
			p.track.CodecDelay = 1
			p.track.Duration = 15 * int64(scale/rate)
			r, err := wav.NewTrackReader(p, 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			if r.Length() != 15 {
				t.Errorf("%d/%d: length %d, want 15", rate, scale, r.Length())
			}
			for _, at := range []int{-1, 0, 7, 15} {
				if at >= 0 {
					if err := r.SeekFrame(int64(at)); err != nil {
						t.Fatal(err)
					}
				}
				got, damage := ints(t, r)
				if damage != 0 || len(got) != 15-max(at, 0) {
					t.Errorf("%d/%d: at %d, got %v, damage %d", rate, scale, at, got, damage)
					continue
				}
				counts(t, "delay", got, 1+max(at, 0), nil)
			}
		}
	}
}
