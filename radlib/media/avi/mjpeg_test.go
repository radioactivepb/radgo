package avi

import (
	"bytes"
	"io"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

// Every picture of Motion JPEG is a key picture, also in files whose index says
// that none is.
func TestMotionJPEGIsAllKeys(t *testing.T) {
	for _, name := range []string{"MJPG", "dmb1", "AVRn", "jpeg"} {
		strh := append([]byte("vids"+name), le32(0, 0, 0, 1, 10, 0, 4, 0, 0, 0, 0, 0)...)
		strf := append(le32(40, 8, 8), make([]byte, 28)...)
		copy(strf[16:], name)
		movi, index := []byte("movi"), []byte(nil)
		for i := range 4 {
			index = append(index, "00dc"...)
			index = append(index, le32(0, uint32(len(movi)), 2)...) // without the flag of a key
			movi = append(movi, chunk("00dc", []byte{byte(i), 1})...)
		}
		file := chunk("RIFF", []byte("AVI "), chunk("LIST", []byte("hdrl"), chunk("LIST", []byte("strl"), chunk("strh", strh), chunk("strf", strf))),
			chunk("LIST", movi), chunk("idx1", index))
		r, err := NewReader(bytes.NewReader(file))
		if err != nil {
			t.Fatal(err)
		}
		k := r.Tracks()[0]
		if k.Codec != media.CodecMJPEG {
			t.Fatalf("%s: codec %q", name, k.Codec)
		}
		n := 0
		for ; ; n++ {
			p, err := r.ReadPacket()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if !p.Key {
				t.Errorf("%s: picture %d isn't a key", name, n)
			}
		}
		if n != 4 {
			t.Errorf("%s: %d pictures", name, n)
		}
		if err := r.Seek(0, media.ToDuration(2, k.Timescale)); err != nil {
			t.Fatal(err)
		}
		if p, err := r.ReadPacket(); err != nil || p.Data[0] != 2 {
			t.Errorf("%s: picture %v after a seek: %v", name, p.Data, err)
		}
	}
}
