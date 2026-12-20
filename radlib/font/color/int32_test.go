package color

import (
	"encoding/binary"
	"testing"
)

// 32-bit offsets and lengths of 2^31 and over must not turn negative in
// a 32-bit int (GOARCH=386), where they passed the bounds checks and
// panicked in a slice expression. Run with GOARCH=386 to cover the bug.

func TestCPALOffsetPast2G(t *testing.T) {
	d := make([]byte, 16)
	binary.BigEndian.PutUint16(d[2:], 1)          // numPaletteEntries
	binary.BigEndian.PutUint16(d[4:], 1)          // numPalettes
	binary.BigEndian.PutUint16(d[6:], 1)          // numColorRecords
	binary.BigEndian.PutUint32(d[8:], 0xFFFFFFF0) // colorRecordsArrayOffset
	f := buildFont(t, 1, map[string][]byte{"CPAL": d})
	if n := f.NumPalettes(); n != 0 {
		t.Errorf("%d palettes, want 0 (table rejected)", n)
	}
}

func TestCBDTLengthPast2G(t *testing.T) {
	// One strike, one format 3 index subtable, glyph 0 in a format 19
	// image (dataLen then PNG bytes) whose dataLen is 0xFFFFFFFF.
	cblc := make([]byte, 8+48+8+12)
	cblc[1] = 3
	binary.BigEndian.PutUint32(cblc[4:], 1)
	p := cblc[8:]
	binary.BigEndian.PutUint32(p, 8+48)
	p[11] = 1
	p[44], p[45], p[46], p[47] = 32, 32, 32, 1
	p = cblc[8+48:]
	p[7] = 8
	p = p[8:]
	p[1], p[3], p[7], p[11] = 3, 19, 4, 8
	cbdt := []byte{0, 3, 0, 0, 0xFF, 0xFF, 0xFF, 0xFF, 1, 2, 3, 4}
	f := buildFont(t, 1, map[string][]byte{"CBLC": cblc, "CBDT": cbdt})
	// The length is past the image: HarfBuzz and a 64-bit build take the
	// rest of the image.
	if got := len(f.PNG(0, 0)); got != 4 {
		t.Errorf("PNG: %d bytes, want 4", got)
	}
}
