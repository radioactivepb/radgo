package mp4

import (
	"bytes"
	"testing"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// fixedTrak is a data track whose stsz claims count samples of one byte
// each, all in one chunk at offset 0: nothing in the file backs them.
func fixedTrak(id, count uint32) []byte {
	var w buf
	w.box("trak", func(w *buf) {
		w.full("tkhd", 0, 0, func(w *buf) {
			w.u32(0)
			w.u32(0)
			w.u32(id)
			w.u32(0)
			w.u32(0)
			w.zeros(8 + 8 + 36 + 8)
		})
		w.box("mdia", func(w *buf) {
			w.full("mdhd", 0, 0, func(w *buf) {
				w.u32(0)
				w.u32(0)
				w.u32(1000)
				w.u32(0)
				w.u16(0)
				w.u16(0)
			})
			w.full("hdlr", 0, 0, func(w *buf) { w.u32(0); w.str("data"); w.zeros(12) })
			w.box("minf", func(w *buf) {
				w.box("stbl", func(w *buf) {
					w.full("stsd", 0, 0, func(w *buf) { w.u32(1); w.box("abcd", func(w *buf) { w.zeros(8) }) })
					w.full("stsz", 0, 0, func(w *buf) { w.u32(1); w.u32(count) })
					w.full("stsc", 0, 0, func(w *buf) { w.u32(1); w.u32(1); w.u32(0xffffffff); w.u32(1) })
					w.full("stco", 0, 0, func(w *buf) { w.u32(1); w.u32(0) })
				})
			})
		})
	})
	return w.b
}

// Fixed-size samples of all tracks together are bounded by the file size,
// so many tracks cannot multiply the allocation (#289).
func TestFixedSizeSamplesAcrossTracks(t *testing.T) {
	tracks, size := 40, 64<<10
	if testutil.RaceEnabled {
		tracks = 10
	}
	var w buf
	w.box("ftyp", func(w *buf) { w.str("isom"); w.u32(0) })
	w.box("moov", func(w *buf) {
		for i := 1; i <= tracks; i++ {
			w.raw(fixedTrak(uint32(i), 1<<26))
		}
	})
	file := append(w.b, make([]byte, size-len(w.b))...)
	rd, err := NewReader(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, ts := range rd.ti {
		total += len(ts.samples)
	}
	if total > len(file) {
		t.Errorf("%d tracks hold %d samples in all, more than the %d bytes of the file", tracks, total, len(file))
	}
	if total == 0 {
		t.Error("no samples at all")
	}
}
