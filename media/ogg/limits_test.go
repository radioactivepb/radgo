package ogg

import (
	"bytes"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/media"
)

// limitFile writes an Opus stream with one packet of each size.
func limitFile(t *testing.T, sizes ...int) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := NewWriter(&buf)
	w.AddTrack(media.Track{Codec: media.CodecOpus, Channels: 2})
	for i, n := range sizes {
		p := make([]byte, n)
		p[0] = 0xfc // CELT 20 ms, one frame
		if err := w.WritePacket(media.Packet{Track: 1, PTS: int64(i) * 960, Data: p}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestMaxPacketZeroMeansDefault is issue #103: zero or negative MaxPacket
// means DefaultMaxPacket, not "refuse every packet".
func TestMaxPacketZeroMeansDefault(t *testing.T) {
	if DefaultMaxPacket != 16<<20 {
		t.Fatalf("DefaultMaxPacket = %d, want 16 MiB", DefaultMaxPacket)
	}
	b := limitFile(t, 100, 70000, 3)
	for _, max := range []int{0, -1} {
		r, err := NewReader(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		r.MaxPacket = max
		if ps := readAll(t, r); len(ps) != 3 || len(ps[1].Data) != 70000 {
			t.Errorf("MaxPacket %d: %d packets", max, len(ps))
		}
	}
}

// TestMaxPacketLimit checks a positive MaxPacket is still used as given.
func TestMaxPacketLimit(t *testing.T) {
	r, err := NewReader(bytes.NewReader(limitFile(t, 100, 70000, 3)))
	if err != nil {
		t.Fatal(err)
	}
	r.MaxPacket = 1000
	var err2 error
	for err2 == nil {
		_, err2 = r.ReadPacket()
	}
	if !strings.Contains(err2.Error(), "larger than 1000") {
		t.Fatalf("70000-byte packet under MaxPacket 1000: %v", err2)
	}
}

