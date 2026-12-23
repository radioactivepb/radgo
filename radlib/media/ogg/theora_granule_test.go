package ogg

import (
	"bytes"
	"io"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

// theoraTrack returns a Theora track whose identification header has
// granule shift 6 and 25 frames per second.
func theoraTrack() media.Track {
	ident := theoraID(16, 16, 25, 1)
	copy(ident[7:], []byte{3, 2, 1}) // the version
	ident[40] = byte(6 << 5 >> 8)
	ident[41] = byte(6 << 5)
	priv := XiphLace([][]byte{ident, {0x81, 't', 'h', 'e', 'o', 'r', 'a'}, {0x82, 't', 'h', 'e', 'o', 'r', 'a'}})
	return media.Track{Kind: media.KindVideo, Codec: media.CodecTheora, FrameRate: 25, CodecPrivate: priv}
}

// Theora granule positions name the last key frame (#294).
func TestTheoraGranuleKeyFrames(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	w.PageSize = 1 // one packet per page, so every granule is visible
	id, err := w.AddTrack(theoraTrack())
	if err != nil {
		t.Fatal(err)
	}
	// Frames 0 and 3 are key frames by their frame headers (bit 0x40
	// clear), whatever Packet.Key says; frame 5 has no frame header
	// (bit 0x80 set) so Packet.Key decides; frame 6 is a dropped (empty)
	// frame, never a key frame.
	pkts := []media.Packet{
		{PTS: 0, Data: []byte{0x00, 1}},
		{PTS: 1, Data: []byte{0x40, 1}},
		{PTS: 2, Data: []byte{0x40, 1}},
		{PTS: 3, Data: []byte{0x00, 1}, Key: false},
		{PTS: 4, Data: []byte{0x40, 1}, Key: true},
		{PTS: 5, Data: []byte{0xff, 1}, Key: true},
		{PTS: 6},
	}
	for _, p := range pkts {
		p.Track = id
		if err := w.WritePacket(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	pr := NewPageReader(bytes.NewReader(buf.Bytes()))
	var got []int64
	for {
		pg, err := pr.ReadPage()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if pg.Granule > 0 {
			got = append(got, pg.Granule)
		}
	}
	r, err := NewReader(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	var pts []int64
	for {
		p, err := r.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		pts = append(pts, p.PTS)
	}
	if want := []int64{0, 1, 2, 3, 4, 5, 6}; !slices.Equal(pts, want) {
		t.Errorf("PTS read back %v, want %v", pts, want)
	}
	g := func(key, since int64) int64 { return key<<6 | since }
	want := []int64{g(1, 0), g(1, 1), g(1, 2), g(4, 0), g(4, 1), g(6, 0), g(6, 1)}
	if !slices.Equal(got, want) {
		t.Errorf("granules %v, want %v", got, want)
	}
}

// A frame further from its key frame than the granule shift allows is an
// error rather than a wrong granule.
func TestTheoraGranuleShiftOverflow(t *testing.T) {
	w := NewWriter(io.Discard)
	id, err := w.AddTrack(theoraTrack())
	if err != nil {
		t.Fatal(err)
	}
	if err := w.WritePacket(media.Packet{Track: id, PTS: 0, Data: []byte{0x00}}); err != nil {
		t.Fatal(err)
	}
	for i := int64(1); i < 64; i++ {
		if err := w.WritePacket(media.Packet{Track: id, PTS: i, Data: []byte{0x40}}); err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
	}
	if err := w.WritePacket(media.Packet{Track: id, PTS: 64, Data: []byte{0x40}}); err == nil {
		t.Error("frame 64 after its key frame with shift 6: no error")
	}
}
