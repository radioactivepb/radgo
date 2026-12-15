package matroska

import (
	"bytes"
	"io"
	"slices"
	"testing"

	"git.radon.win/radon/radlib-go/media"
)

func readAllPackets(t *testing.T, b []byte) []media.Packet {
	t.Helper()
	r, err := NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	var out []media.Packet
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
}

// A cluster that starts at a negative PTS keeps its blocks' timestamps
// (#296).
func TestWriterNegativePTS(t *testing.T) {
	ws := &memWS{}
	w := NewWriter(ws)
	id, _ := w.AddTrack(media.Track{Kind: media.KindVideo, Codec: media.CodecVP9, Width: 16, Height: 16})
	want := []int64{-40, 0, 40, 80, 2000, 2040}
	for _, pts := range want {
		if err := w.WritePacket(media.Packet{Track: id, PTS: pts, Key: pts == -40 || pts == 2000, Data: []byte{1, 2, 3}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.WritePacket(media.Packet{Track: id, PTS: -40000, Key: true, Data: []byte{1}}); err == nil {
		t.Error("PTS -40 s: no error")
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	var got []int64
	for _, p := range readAllPackets(t, ws.b) {
		got = append(got, p.PTS)
	}
	if !slices.Equal(got, want) {
		t.Errorf("PTS read back %v, want %v", got, want)
	}
}
