package matroska

import (
	"bytes"
	"encoding/binary"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

func TestMotionJPEG(t *testing.T) {
	header := make([]byte, 40)
	binary.LittleEndian.PutUint32(header, 40)
	copy(header[16:], "MJPG")
	for _, c := range []struct {
		id      string
		private []byte
		codec   string
	}{
		{"V_MJPEG", nil, media.CodecMJPEG},
		{"V_MS/VFW/FOURCC", header, media.CodecMJPEG},
		{"V_QUICKTIME", []byte("\x00\x00\x00\x56mjpa and so on"), media.CodecMJPEG},
		{"V_QUICKTIME", []byte("\x00\x00\x00\x56SVQ3 and so on"), "V_QUICKTIME"},
	} {
		r, err := NewReader(bytes.NewReader(buildMKV([]testTrack{{num: 1, codec: c.id, private: c.private}}, []testBlock{{track: 1, data: []byte{1}}})))
		if err != nil {
			t.Fatal(err)
		}
		if k := r.Tracks()[0]; k.Codec != c.codec || k.Codec == media.CodecMJPEG && k.CodecPrivate != nil {
			t.Errorf("%s: %q, %x", c.id, k.Codec, k.CodecPrivate)
		}
	}
}

// The order of the fields is QuickTime's in CodecPrivate, and where it means
// the same, Matroska's in the file.
func TestMotionJPEGRoundTrip(t *testing.T) {
	for _, c := range []struct{ private, want []byte }{{nil, nil}, {[]byte{1, 0}, nil}, {[]byte{2, 1}, []byte{2, 1}}, {[]byte{2, 6}, []byte{2, 6}}, {[]byte{2, 9}, nil}} {
		var b bytes.Buffer
		w := NewWriter(&b)
		id, err := w.AddTrack(media.Track{Codec: media.CodecMJPEG, Width: 16, Height: 16, FrameRate: 25, CodecPrivate: c.private})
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
		if k := r.Tracks()[0]; k.Codec != media.CodecMJPEG || k.Kind != media.KindVideo || !bytes.Equal(k.CodecPrivate, c.want) {
			t.Errorf("%x: track %+v", c.private, k)
		}
	}
}
