package matroska

import (
	"bytes"
	"io"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

// What a packet has beside its data is written with it and read back.
func TestAdditional(t *testing.T) {
	tracks := []media.Track{
		{Kind: media.KindVideo, Codec: media.CodecVP9, Width: 16, Height: 16},
		{Kind: media.KindAudio, Codec: "A_WAVPACK4", SampleRate: 8000, Channels: 2, CodecPrivate: []byte{0x10, 4}},
	}
	in := []media.Packet{
		{Track: 1, Key: true, Data: []byte("frame 1"), Additional: []byte("alpha 1")},
		{Track: 2, Key: true, Data: []byte("sound 1"), Additional: []byte("correction 1")},
		{Track: 1, PTS: 40, Duration: 40, Data: []byte("frame 2"), Additional: []byte("alpha 2")},
		{Track: 2, PTS: 40, Key: true, Data: []byte("sound 2")},
	}
	var buf bytes.Buffer
	w := NewWriter(&buf)
	for _, tr := range tracks {
		if _, err := w.AddTrack(tr); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range in {
		if err := w.WritePacket(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	// The correction of WavPack has to be announced by its track.
	if !bytes.Contains(buf.Bytes(), []byte{0x55, 0xEE, 0x81, 1}) {
		t.Error("no MaxBlockAdditionID")
	}
	r, err := NewReader(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range in {
		p, err := r.ReadPacket()
		if err != nil {
			t.Fatal(i, err)
		}
		if p.Track != want.Track || p.Key != want.Key || !bytes.Equal(p.Data, want.Data) || !bytes.Equal(p.Additional, want.Additional) {
			t.Errorf("packet %d is %+v, want %+v", i, p, want)
		}
	}
	if _, err := r.ReadPacket(); err != io.EOF {
		t.Error(err)
	}
}
