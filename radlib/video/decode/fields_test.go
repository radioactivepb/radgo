package decode_test

import (
	"bytes"
	"io"
	"os"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/mp4"
	"git.radon.win/radon/radgo/radlib/video/decode"
)

// The two images of an interlaced packet become one frame, in the order that
// the file tells. The sum is that of ffmpeg's frame.
func TestMotionJPEGFields(t *testing.T) {
	data := mustRead(t, "../../media/mp4/testdata/mjpeg-fields.mov")
	for _, lower := range []bool{true, false} {
		if !lower {
			at := bytes.Index(data, []byte("fiel"))
			data = slices.Clone(data)
			data[at+5] = 1
		}
		r, err := mp4.NewReader(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		d, err := decode.Open(r.Tracks()[0], nil)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for {
			p, err := r.ReadPacket()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			frames, err := d.Decode(p)
			if err != nil {
				t.Fatal(err)
			}
			rest, err := d.Drain()
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range append(frames, rest...) {
				want := "e554f905851d0ef305cbbb7917113b64"
				if lower {
					want = "f2cabc338a6552b383eae9577d867469"
				}
				if f.Height != 160 || !f.Interlaced || f.TopFirst == lower || f.Color != (media.ColorInfo{Matrix: 5, FullRange: true, BitDepth: 8}) || sum(t, f) != want {
					t.Errorf("lower field first: %v; height %d, top first %v, %+v", lower, f.Height, f.TopFirst, f.Color)
				}
				f.Release()
				n++
			}
		}
		d.Close()
		if n != 2 {
			t.Errorf("%d frames", n)
		}
	}
}

func mustRead(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
