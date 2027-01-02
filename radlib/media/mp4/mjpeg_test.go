package mp4

import (
	"bytes"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

// The file has Motion JPEG of the kind "mjpa", interlaced with the lower field
// first, as ffmpeg muxes it.
func TestMotionJPEG(t *testing.T) {
	data, err := os.ReadFile("testdata/mjpeg-fields.mov")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"mjpa", "mjpb", "jpeg", "AVDJ"} {
		r, err := NewReader(bytes.NewReader(bytes.Replace(data, []byte("mjpa"), []byte(name), 1)))
		if err != nil {
			t.Fatal(err)
		}
		k := r.Tracks()[0]
		if k.Codec != media.CodecMJPEG || !bytes.Equal(k.CodecPrivate, []byte{2, 6}) || k.Width != 128 || k.Height != 160 {
			t.Errorf("%s: %+v", name, k)
		}
		if p, err := r.ReadPacket(); err != nil || !p.Key || !bytes.HasPrefix(p.Data, []byte{0xff, 0xd8}) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// MPEG-4 has a number for JPEG too.
func TestMotionJPEGInMP4V(t *testing.T) {
	data, err := os.ReadFile("../../video/decode/testdata/mpeg4.mp4")
	if err != nil {
		t.Fatal(err)
	}
	at := bytes.Index(data, []byte("esds"))
	i := bytes.IndexByte(data[at:at+40], 0x20)
	data[at+i] = 0x6c
	r, err := NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if k := r.Tracks()[0]; k.Codec != media.CodecMJPEG || k.CodecPrivate != nil {
		t.Errorf("%q, %x", k.Codec, k.CodecPrivate)
	}
}
