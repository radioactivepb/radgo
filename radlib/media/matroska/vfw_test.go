package matroska

import (
	"bytes"
	"encoding/binary"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

// Files made from AVI files have the header of Video for Windows, which names
// the codec, and after it what belongs to the codec.
func TestMPEG4InVFW(t *testing.T) {
	header := make([]byte, 40)
	binary.LittleEndian.PutUint32(header, 40)
	copy(header[16:], "XVID")
	own := []byte{0, 0, 1, 0x20, 0x12}
	for _, c := range []struct {
		id            string
		private, want []byte
		codec         string
	}{
		{"V_MS/VFW/FOURCC", header, nil, media.CodecMPEG4},
		{"V_MS/VFW/FOURCC", append(bytes.Clone(header), own...), own, media.CodecMPEG4},
		{"V_MS/VFW/FOURCC", header[:39], header[:39], "V_MS/VFW/FOURCC"},
		{"V_MPEG4/ISO/SP", own, own, media.CodecMPEG4},
		{"V_MPEG4/ISO/ASP", own, own, media.CodecMPEG4},
		{"V_MPEG4/ISO/AP", own, own, media.CodecMPEG4},
	} {
		r, err := NewReader(bytes.NewReader(buildMKV([]testTrack{{num: 1, codec: c.id, private: c.private}}, []testBlock{{track: 1, data: []byte{1}}})))
		if err != nil {
			t.Fatal(err)
		}
		k := r.Tracks()[0]
		if k.Codec != c.codec || !bytes.Equal(k.CodecPrivate, c.want) || (k.CodecPrivate == nil) != (c.want == nil) {
			t.Errorf("%s with %d bytes: %q, %x", c.id, len(c.private), k.Codec, k.CodecPrivate)
		}
	}
}

func TestMPEG4RoundTrip(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b)
	id, err := w.AddTrack(media.Track{Codec: media.CodecMPEG4, Width: 16, Height: 16, FrameRate: 25, CodecPrivate: []byte{0, 0, 1, 0x20}})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.WritePacket(media.Packet{Track: id, Key: true, Data: []byte{1, 2}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := NewReader(bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if k := r.Tracks()[0]; k.Codec != media.CodecMPEG4 || k.Kind != media.KindVideo || len(k.CodecPrivate) != 4 {
		t.Errorf("track %+v", k)
	}
}
