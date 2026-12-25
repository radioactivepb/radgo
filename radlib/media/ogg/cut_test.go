package ogg

import (
	"bytes"
	"io"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

// TestCutPageHeader: a file that was cut off ends with io.EOF wherever the
// cut is, also inside the header of a page.
func TestCutPageHeader(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b)
	w.PageSize = 1
	id, err := w.AddTrack(media.Track{Kind: media.KindAudio, Codec: media.CodecOpus, Channels: 1, SampleRate: 48000, Timescale: 48000})
	if err != nil {
		t.Fatal(err)
	}
	start := 0
	for i := range 4 {
		if i == 2 {
			start = b.Len()
		}
		p := media.Packet{Track: id, PTS: int64(i) * 960, DTS: int64(i) * 960, Duration: 960, Data: []byte{0xf8, 1, 2, 3}}
		if err := w.WritePacket(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	for cut := start; cut < b.Len(); cut++ {
		r, err := NewReader(bytes.NewReader(b.Bytes()[:cut]))
		for err == nil {
			_, err = r.ReadPacket()
		}
		if err != io.EOF {
			t.Errorf("cut at %d: %v", cut, err)
		}
	}
}
