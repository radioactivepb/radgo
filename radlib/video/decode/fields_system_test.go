package decode_test

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
)

// The system's H.265 decoder gives out the fields, and Decoder makes frames of
// them: those that ffmpeg makes by weaving the fields of its own decoder.
func TestFieldClips(t *testing.T) {
	for name, top := range map[string]bool{"h265-fields-tff.mp4": true, "h265-fields-bff.mp4": false} {
		t.Run(name, func(t *testing.T) {
			f := load(t, clip{name: name})
			d := open(t, f, nil)
			t.Logf("%+v", d.Info())
			again := func(packets []media.Packet) {
				n := 0
				got := func(v *video.Frame) {
					defer v.Release()
					if n >= len(f.sums) {
						t.Fatalf("more than %d frames", n)
					}
					if v.Width != 160 || v.Height != 128 || !v.Interlaced || v.TopFirst != top {
						t.Errorf("frame %d: %d x %d, interlaced %v, top first %v", n, v.Width, v.Height, v.Interlaced, v.TopFirst)
					}
					if w, h := v.DisplaySize(); w != 160 || h != 128 {
						t.Errorf("frame %d: shown at %d x %d", n, w, h)
					}
					if s := sum(t, v); s != f.sums[n] {
						t.Errorf("frame %d: picture %s, want %s (%s)", n, s, f.sums[n], find(f.sums, s))
					}
					n++
				}
				feed(t, d, packets, got)
				drain(t, d, got)
				if n != len(f.sums) {
					t.Errorf("%d frames, want %d", n, len(f.sums))
				}
			}
			again(f.packets)
			// Again after Drain, and after a Reset in the middle.
			again(f.packets)
			feed(t, d, f.packets[:len(f.packets)/2+1], func(v *video.Frame) { v.Release() })
			if err := d.Reset(); err != nil {
				t.Fatal(err)
			}
			again(f.packets)
		})
	}
}
