package matroska

import (
	"bytes"
	"compress/zlib"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/media/internal/pktdur"
)

// TestSeekLargeVorbisHeader: every Seek read the setup header of each Vorbis
// track again, and zlib lets a file of 64 KB have one of 63 MB: 20 Seeks of it
// took 28 s. Here it has 32 MB.
func TestSeekLargeVorbisHeader(t *testing.T) {
	ident := make([]byte, 30)
	ident[0] = 1
	copy(ident[1:], "vorbis")
	setup := make([]byte, 32<<20)
	setup[0] = 5
	private := append(append([]byte{2, 30, 1}, ident...), 3)
	private = append(private, setup...)
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write(private)
	zw.Close()
	var w ElementWriter
	w.Master(idEBML, func(w *ElementWriter) { w.String(idDocType, "matroska") })
	w.Master(idSegment, func(w *ElementWriter) {
		w.Master(idTracks, func(w *ElementWriter) {
			w.Master(idTrackEntry, func(w *ElementWriter) {
				w.Uint(idTrackNumber, 1)
				w.Uint(idTrackType, 2)
				w.String(idCodecID, "A_VORBIS")
				w.Bytes(idCodecPrivate, z.Bytes())
				w.Master(idContentEncodings, func(w *ElementWriter) {
					w.Master(idContentEncoding, func(w *ElementWriter) { w.Uint(idContentEncodingScope, scopePrivate) })
				})
			})
		})
		w.Master(idCluster, func(w *ElementWriter) {
			w.Uint(idTimestamp, 0)
			w.Bytes(idSimpleBlock, []byte{0x81, 0, 0, 0x80, 0})
		})
	})
	r, err := NewReader(bytes.NewReader(w.Buf))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(r.Tracks()[0].CodecPrivate); n != len(private) {
		t.Fatal("CodecPrivate of", n)
	}
	start := time.Now()
	for range 20 {
		if err := r.Seek(1, 0); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("20 Seeks took %v", d)
	}
}

// TestPaddedVorbisSetup: zero bytes after a setup header, which are passed
// over at once, do not change its modes.
func TestPaddedVorbisSetup(t *testing.T) {
	// One mode with a long block, after the number of modes, 1.
	ident := make([]byte, 30)
	ident[0] = 1
	copy(ident[1:], "vorbis")
	ident[28] = 0xb8
	setup := append([]byte{5}, bytes.Repeat([]byte{0xff}, 20)...)
	bit := len(setup) * 8
	put := func(v uint64, n int) {
		for i := range n {
			if bit == len(setup)*8 {
				setup = append(setup, 0)
			}
			setup[bit/8] |= byte(v>>i&1) << (bit % 8)
			bit++
		}
	}
	put(0, 6)  // one mode
	put(1, 1)  // long
	put(0, 32) // window and transform
	put(0, 8)  // mapping
	put(1, 1)  // framing
	for _, padding := range []int{0, 1, 13, 14, 200} {
		v := pktdur.NewVorbis(ident, append(bytes.Clone(setup), make([]byte, padding)...))
		if v == nil {
			t.Errorf("padding of %d: no modes", padding)
			continue
		}
		v.Next([]byte{0})
		if n := v.Next([]byte{0}); n != 1024 {
			t.Errorf("padding of %d: %d samples", padding, n)
		}
	}
}
