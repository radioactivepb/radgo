package mp4_test

import (
	"bytes"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/mp4"
)

// The header of a fragmented file says nothing of how long it plays: a
// seekable one gets it from its fragments.
func TestFragmentedDuration(t *testing.T) {
	var out bytes.Buffer
	w := mp4.NewWriter(&out)
	w.Fragmented = true
	id, err := w.AddTrack(media.Track{Kind: media.KindVideo, Codec: media.CodecVP9, Width: 16, Height: 16, Timescale: 1000})
	if err != nil {
		t.Fatal(err)
	}
	for i := range int64(100) {
		if err := w.WritePacket(media.Packet{Track: id, PTS: i * 40, DTS: i * 40, Duration: 40, Key: i%25 == 0, Data: []byte{1, 2, 3}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := mp4.NewReader(bytes.NewReader(out.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if tr := r.Tracks()[0]; tr.Duration != 4000 || tr.FrameRate != 25 {
		t.Errorf("Duration %d, FrameRate %v; want 4000 and 25", tr.Duration, tr.FrameRate)
	}
}
