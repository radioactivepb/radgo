package ico

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"io"
	"math"
	"runtime"
	"testing"
)

// oneEntry is an ICO file with one entry of directory size w x h (0 is
// 256) holding data.
func oneEntry(w, h byte, data []byte) []byte {
	file := []byte{0, 0, 1, 0, 1, 0, w, h, 0, 0, 1, 0, 32, 0}
	file = binary.LittleEndian.AppendUint32(file, uint32(len(data)))
	file = binary.LittleEndian.AppendUint32(file, 22)
	return append(file, data...)
}

func allocated(fn func()) uint64 {
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	fn()
	runtime.ReadMemStats(&m1)
	return m1.TotalAlloc - m0.TotalAlloc
}

// #560: a PNG entry over MaxPixels is refused from its header.
func TestPNGEntryMaxPixels(t *testing.T) {
	var p bytes.Buffer
	if err := png.Encode(&p, image.NewGray(image.Rect(0, 0, 4096, 4096))); err != nil {
		t.Fatal(err)
	}
	file := oneEntry(0, 0, p.Bytes())
	var err error
	n := allocated(func() { _, err = (&Decoder{MaxPixels: 1 << 16}).DecodeEntry(file, 0) })
	if !errors.Is(err, ErrTooLarge) || n > 1<<20 {
		t.Errorf("DecodeEntry: %v, %d KiB allocated", err, n>>10)
	}
	n = allocated(func() { _, _, err = DecodeMax(bytes.NewReader(file), 1<<16) })
	if !errors.Is(err, ErrTooLarge) || n > 1<<20 {
		t.Errorf("DecodeMax: %v, %d KiB allocated", err, n>>10)
	}
	if _, err := (&Decoder{MaxPixels: 4096 * 4096}).DecodeEntry(file, 0); err != nil {
		t.Errorf("at the limit: %v", err)
	}
}

// #559: zero is the default, negative is no limit, and a very large
// maxPixels does not wrap the entry size bound.
func TestDecodeMaxNoLimit(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 1024, 1024)) // noise: a PNG entry over 1 MiB
	s := uint32(1)
	for i := range m.Pix {
		s = s*1664525 + 1013904223
		m.Pix[i] = byte(s >> 24)
	}
	var p bytes.Buffer
	png.Encode(&p, m)
	file := oneEntry(0, 0, p.Bytes())
	for _, mp := range []int{0, math.MaxInt / 4, math.MaxInt, -1, math.MinInt} {
		if _, _, err := DecodeMax(bytes.NewReader(file), mp); err != nil {
			t.Errorf("maxPixels %d refuses a 1024x1024 entry: %v", mp, err)
		}
	}
	// 4096x4097 is over the default and within no limit.
	var big bytes.Buffer
	png.Encode(&big, image.NewGray(image.Rect(0, 0, 4096, 4097)))
	file = oneEntry(0, 0, big.Bytes())
	if _, err := new(Decoder).DecodeEntry(file, 0); !errors.Is(err, ErrTooLarge) {
		t.Errorf("zero MaxPixels: %v, want the default limit", err)
	}
	if _, err := (&Decoder{MaxPixels: -1}).DecodeEntry(file, 0); err != nil {
		t.Errorf("negative MaxPixels: %v", err)
	}
	// MaxEntries: negative is no limit.
	dir := []byte{0, 0, 1, 0, 0x10, 0x10} // 4112 entries
	dir = append(dir, make([]byte, 16*4112)...)
	if _, err := new(Decoder).Parse(dir); !errors.Is(err, ErrTooLarge) {
		t.Errorf("zero MaxEntries: %v", err)
	}
	if _, err := (&Decoder{MaxEntries: -1}).Parse(dir); errors.Is(err, ErrTooLarge) {
		t.Errorf("negative MaxEntries: %v", err)
	}
}

// frev-L LOW: a DIB entry whose header says 4096x4096 under a 16x16
// directory entry is refused before its pixels are allocated.
func TestDIBSizeBeforeDecode(t *testing.T) {
	var buf bytes.Buffer
	if err := Encode(&buf, []image.Image{image.NewNRGBA(image.Rect(0, 0, 16, 16))}); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	off := binary.LittleEndian.Uint32(b[18:])
	binary.LittleEndian.PutUint32(b[off+4:], 4096)
	binary.LittleEndian.PutUint32(b[off+8:], 2*4096)
	var err error
	n := allocated(func() { _, err = new(Decoder).DecodeEntry(b, 0) })
	if !errors.Is(err, ErrFormat) || n > 1<<20 {
		t.Errorf("%v, %d KiB allocated", err, n>>10)
	}
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

// frev-L LOW: a reader's own error is not reported as truncation.
func TestReadErrorKept(t *testing.T) {
	boom := errors.New("boom")
	if _, err := Decode(errReader{boom}); !errors.Is(err, boom) {
		t.Errorf("directory: %v", err)
	}
	if _, err := Decode(bytes.NewReader([]byte{0, 0, 1})); !errors.Is(err, ErrFormat) || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("short directory: %v", err)
	}
	var buf bytes.Buffer
	Encode(&buf, []image.Image{image.NewNRGBA(image.Rect(0, 0, 16, 16))})
	dir := buf.Bytes()[:22]
	if _, err := Decode(io.MultiReader(bytes.NewReader(dir), errReader{boom})); !errors.Is(err, boom) {
		t.Errorf("entry: %v", err)
	}
	if _, err := Decode(bytes.NewReader(dir)); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("short entry: %v", err)
	}
}
