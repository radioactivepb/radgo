package mp4

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
)

// sharedSamples returns a file with an Opus track of n samples of size bytes,
// all of them the same bytes of it.
func sharedSamples(n, size int) []byte {
	file := func(at uint32) []byte {
		var w buf
		w.box("ftyp", func(w *buf) { w.str("isom"); w.u32(0); w.str("isom") })
		w.box("moov", func(w *buf) {
			w.box("trak", func(w *buf) {
				w.full("tkhd", 0, 3, func(w *buf) { w.u32(0); w.u32(0); w.u32(1); w.zeros(68) })
				w.box("mdia", func(w *buf) {
					w.full("mdhd", 0, 0, func(w *buf) { w.u32(0); w.u32(0); w.u32(48000); w.u32(0); w.u32(0) })
					w.full("hdlr", 0, 0, func(w *buf) { w.u32(0); w.str("soun"); w.zeros(13) })
					w.box("minf", func(w *buf) {
						w.box("stbl", func(w *buf) {
							w.full("stsd", 0, 0, func(w *buf) {
								w.u32(1)
								w.box("Opus", func(w *buf) {
									w.zeros(6)
									w.u16(1)
									w.zeros(8)
									w.u16(2)
									w.u16(16)
									w.u32(0)
									w.u32(48000 << 16)
									w.box("dOps", func(w *buf) {
										w.u8(0)
										w.u8(2)
										w.u16(0)
										w.u32(48000)
										w.u16(0)
										w.u8(0)
									})
								})
							})
							w.full("stsz", 0, 0, func(w *buf) { w.u32(uint32(size)); w.u32(uint32(n)) })
							w.full("stsc", 0, 0, func(w *buf) { w.u32(1); w.u32(1); w.u32(1); w.u32(1) })
							w.full("stco", 0, 0, func(w *buf) {
								w.u32(uint32(n))
								for range n {
									w.u32(at)
								}
							})
						})
					})
				})
			})
		})
		w.box("mdat", func(w *buf) { w.zeros(size) })
		return w.b
	}
	return file(uint32(len(file(0)) - size))
}

// TestSharedSamples: a file of 1 MB whose tables name its bytes again and
// again made ReadPacket return 20 GB.
func TestSharedSamples(t *testing.T) {
	if _, err := NewReader(bytes.NewReader(sharedSamples(20000, 1<<20))); !errors.Is(err, ErrTooLarge) || !errors.Is(err, media.ErrTooLarge) {
		t.Errorf("20 GB of samples: %v", err)
	}
	// The caller can say that it is meant, as for a loop of many hours.
	r, err := NewReaderOptions(bytes.NewReader(sharedSamples(20000, 1<<20)), &ReaderOptions{MaxPacket: -1})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := r.ReadPacket(); err != nil || len(p.Data) != 1<<20 {
		t.Error(len(p.Data), err)
	}
	// Some samples that share bytes are fine.
	r, err = NewReader(bytes.NewReader(sharedSamples(200, 1<<20)))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for ; err == nil; n++ {
		_, err = r.ReadPacket()
	}
	if n != 201 || err != io.EOF {
		t.Error(n-1, "samples,", err)
	}
}
