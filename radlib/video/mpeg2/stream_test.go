package mpeg2

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"hash"
	"testing"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

func init() { codec.DebugPanics = true }

// split cuts a stream into packets of one picture each, with the headers
// before it.
func split(data []byte) [][]byte {
	var packets [][]byte
	start, slices := 0, false
	for at := 0; ; {
		n := bytes.Index(data[at:], startCode)
		if n < 0 || at+n+3 >= len(data) {
			return append(packets, data[start:])
		}
		at += n
		c := data[at+3]
		if slices && (c == codePicture || c == codeSequence || c == codeGroup) {
			packets = append(packets, data[start:at])
			start, slices = at, false
		}
		slices = slices || codeSliceMin <= c && c <= codeSliceMax
		at += 3
	}
}

// addTo adds the samples of a frame to a checksum, without what lies beside
// them.
func addTo(h hash.Hash, f *Frame) {
	for i, p := range f.Planes {
		w := f.Width
		if i > 0 {
			w = (w + f.SubsamplingX) >> f.SubsamplingX
		}
		for ; len(p) > 0; p = p[f.Strides[i]:] {
			h.Write(p[:w])
		}
	}
}

// decodeAll returns the checksum of each frame of a stream.
func decodeAll(t testing.TB, d *Decoder, packets [][]byte) (sums []string, damaged int) {
	add := func(frames []*Frame, err error) {
		if err != nil {
			t.Fatalf("after %d frames: %v", len(sums), err)
		}
		for _, f := range frames {
			h := md5.New()
			addTo(h, f)
			sums = append(sums, hex.EncodeToString(h.Sum(nil)))
			if f.Damaged {
				damaged++
			}
			f.Release()
		}
	}
	var buf []byte // a caller may use its memory again
	for i, p := range packets {
		clear(buf)
		buf = append(buf[:0], p...)
		add(d.Push(buf, int64(i)))
	}
	add(d.Drain())
	return sums, damaged
}
