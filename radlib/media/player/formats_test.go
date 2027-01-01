package player

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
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

// TestDTS has a file whose default sound is DTS, for which there is no
// decoder: the other sound is taken, and without one the error names DTS.
func TestDTS(t *testing.T) {
	picture := media.Track{ID: 1, Kind: media.KindVideo, Codec: media.CodecAV1, Default: true}
	dts := media.Track{ID: 2, Kind: media.KindAudio, Codec: media.CodecDTS, Default: true}
	ac3 := media.Track{ID: 3, Kind: media.KindAudio, Codec: media.CodecAC3}
	aac := media.Track{ID: 4, Kind: media.KindAudio, Codec: media.CodecAAC, Default: true}
	for _, c := range []struct {
		tracks    []media.Track
		ask, want int
	}{
		{[]media.Track{picture, dts, ac3}, 0, 3},
		{[]media.Track{picture, ac3, dts}, 0, 3},
		{[]media.Track{dts, ac3, aac}, 0, 4},
		{[]media.Track{picture, dts, ac3}, 2, 2}, // asked for
		{[]media.Track{picture, dts}, 0, 2},
		{[]media.Track{picture}, 0, Off},
	} {
		if got := (&Player{tracks: c.tracks}).choose(media.KindAudio, c.ask); got != c.want {
			t.Errorf("%v: track %d, want %d", c.tracks, got, c.want)
		}
	}
	_, err := New(&filmReader{tracks: []media.Track{dts}}, nil)
	if !errors.Is(err, ErrUnsupported) || !strings.Contains(err.Error(), "DTS sound") {
		t.Error(err)
	}
}
