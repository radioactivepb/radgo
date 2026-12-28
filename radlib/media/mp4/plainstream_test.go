package mp4

import (
	"bytes"
	"io"
	"os"
	"reflect"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

// A file with its tables in front can be read without Seek.
func TestPlainStream(t *testing.T) {
	b, err := os.ReadFile("../alac/testdata/stereo.m4a")
	if err != nil {
		t.Fatal(err)
	}
	read := func(r io.Reader) (ts []media.Track, ps []media.Packet) {
		d, err := NewReader(r)
		if err != nil {
			t.Fatal(err)
		}
		for {
			p, err := d.ReadPacket()
			if err == io.EOF {
				return d.Tracks(), ps
			}
			if err != nil {
				t.Fatal(err)
			}
			ps = append(ps, p)
		}
	}
	wantTracks, want := read(bytes.NewReader(b))
	tracks, got := read(struct{ io.Reader }{bytes.NewReader(b)})
	if len(want) < 2 || !reflect.DeepEqual(got, want) || !reflect.DeepEqual(tracks, wantTracks) {
		t.Errorf("%d packets, not %d", len(got), len(want))
	}
	if x := tracks[0]; x.Codec != media.CodecALAC || len(x.CodecPrivate) != 24 || x.Duration != 12000 || !x.ExactEnd {
		t.Errorf("%+v", x)
	}
}
