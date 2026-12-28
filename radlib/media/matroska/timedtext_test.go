package matroska_test

import (
	"bytes"
	"io"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/matroska"
)

// A tx3g track copied from an MP4 file is written as plain text.
func TestWriteTimedText(t *testing.T) {
	var out bytes.Buffer
	w := matroska.NewWriter(&out)
	id, err := w.AddTrack(media.Track{Kind: media.KindSubtitle, Codec: media.CodecText, Timescale: 1000,
		CodecPrivate: []byte("\x00\x00\x00\x08tx3g")})
	if err != nil {
		t.Fatal(err)
	}
	samples := []string{
		"\x00\x05Hello\x00\x00\x00\x0astyl\x00\x00",
		"\x00\x00",                   // a pause
		"\x00\x06\xfe\xff\x00H\x00i", // UTF-16, big-endian
		"\x00\x06\xff\xfeH\x00i\x00", // and little-endian
		"\x00\x09short",              // says more than there is
		"",
	}
	for i, s := range samples {
		if err := w.WritePacket(media.Packet{Track: id, PTS: int64(i) * 1000, Duration: 500, Data: []byte(s)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := matroska.NewReader(bytes.NewReader(out.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if p := r.Tracks()[0].CodecPrivate; len(p) != 0 {
		t.Errorf("CodecPrivate %q", p)
	}
	var got []string
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, string(p.Data))
	}
	want := []string{"Hello", "Hi", "Hi", "short"}
	if len(got) != len(want) {
		t.Fatalf("got %q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("packet %d: %q, want %q", i, got[i], want[i])
		}
	}
}
