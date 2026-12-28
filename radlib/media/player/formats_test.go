package player

import (
	"bytes"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/media/audio"
)

// TestSoundFormats opens sound by the start of a file and by a track's codec.
func TestSoundFormats(t *testing.T) {
	for _, name := range []string{"../ac3/testdata/surround.ac3", "../ac3/testdata/surround.mp4", "../aac/testdata/surround.aac", "../aac/testdata/lc.m4a", "../alac/testdata/stereo.m4a"} {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		head := b[:min(len(b), headSize)]
		d, err := openContainer(head, bytes.NewReader(b))
		if err != nil {
			t.Fatal(name, err)
		}
		var s audio.Decoder
		if d != nil {
			s, err = openSoundTrack(d, d.Tracks()[0])
		} else {
			s, err = openSoundFile(head, bytes.NewReader(b))
		}
		if err != nil {
			t.Error(name, err)
			continue
		}
		if n, err := s.ReadFloat32(make([]float32, 100*s.Format().Channels)); n == 0 || err != nil {
			t.Error(name, n, err)
		}
	}
}
