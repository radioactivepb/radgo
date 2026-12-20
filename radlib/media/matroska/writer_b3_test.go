package matroska

import (
	"bytes"
	"io"
	"slices"
	"testing"

	"git.radon.win/radon/radlib-go/v2/media"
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

// Subtitle packets keep their Duration, which nothing else can supply
// (#295).
func TestWriterSubtitleDuration(t *testing.T) {
	ws := &memWS{}
	w := NewWriter(ws)
	id, _ := w.AddTrack(media.Track{Kind: media.KindSubtitle, Codec: media.CodecText})
	in := []media.Packet{
		{Track: id, PTS: 1000, Duration: 2500, Key: true, Data: []byte("hello")},
		{Track: id, PTS: 9000, Duration: 1500, Key: true, Data: []byte("world")},
		{Track: id, PTS: 12000, Key: true, Data: []byte("no duration")},
	}
	for _, p := range in {
		if err := w.WritePacket(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	got := readAllPackets(t, ws.b)
	if len(got) != len(in) {
		t.Fatalf("read %d packets, want %d", len(got), len(in))
	}
	for i, p := range got {
		if p.PTS != in[i].PTS || p.Duration != in[i].Duration || string(p.Data) != string(in[i].Data) || !p.Key {
			t.Errorf("packet %d: PTS %d Duration %d %q key %v, want PTS %d Duration %d %q key true",
				i, p.PTS, p.Duration, p.Data, p.Key, in[i].PTS, in[i].Duration, in[i].Data)
		}
	}
}

// The A_AAC fallback CodecPrivate stores a channelConfiguration, not the
// channel count (#291).
func TestAACConfigChannels(t *testing.T) {
	for ch, want := range map[int]int{1: 1, 2: 2, 6: 6, 7: 11, 8: 7, 9: 0, 24: 13} {
		c := aacConfig(48000, ch)
		if got := int(c[1]>>3) & 15; got != want {
			t.Errorf("%d channels: channelConfiguration %d, want %d", ch, got, want)
		}
	}
}
