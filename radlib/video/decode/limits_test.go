package decode_test

import (
	"errors"
	"testing"

	"git.radon.win/radon/radgo/radlib/video/decode"
)

// A picture over Options.MaxPixels is refused with ErrTooLarge, whatever
// decodes it, and also if only the stream tells its size.
func TestMaxPixels(t *testing.T) {
	for _, name := range []string{"h264.mp4", "h265.mp4", "vp9.webm", "av1.mp4", "mpeg2.mkv", "vp8.webm", "mpeg4.mp4", "xvid.avi", "theora.ogv", "mjpeg.avi"} {
		t.Run(name, func(t *testing.T) {
			f := load(t, clip{name: name})
			track, packets := f.track, f.packets
			area := track.Width * track.Height
			if area > 0 {
				if _, err := decode.Open(track, &decode.Options{MaxPixels: area - 1}); !errors.Is(err, decode.ErrTooLarge) || !errors.Is(err, decode.ErrUnsupported) {
					t.Errorf("Open: %v, want ErrTooLarge", err)
				}
			}
			// The file says nothing of the size.
			track.Width, track.Height, track.DisplayWidth, track.DisplayHeight = 0, 0, 0, 0
			d, err := decode.Open(track, &decode.Options{MaxPixels: 256})
			if errors.Is(err, decode.ErrTooLarge) {
				return
			}
			if err != nil {
				t.Skip(err)
			}
			defer d.Close()
			found := false
			for _, p := range packets {
				frames, err := d.Decode(p)
				found = found || errors.Is(err, decode.ErrTooLarge)
				if len(frames) > 0 {
					t.Fatal("a picture over the limit")
				}
				if errors.Is(err, decode.ErrLost) {
					break
				}
			}
			frames, err := d.Drain()
			if found = found || errors.Is(err, decode.ErrTooLarge); !found || len(frames) > 0 {
				t.Errorf("%d frames, %v, want ErrTooLarge", len(frames), err)
			}
		})
	}
}
